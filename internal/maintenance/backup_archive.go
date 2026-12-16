package maintenance

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

type manifest struct {
	Format  int               `json:"catdori_snapshot"`
	Schema  int               `json:"schema"`
	Created time.Time         `json:"created"`
	SHA256  map[string]string `json:"sha256"`
}

const manifestName = "manifest.json"

// Only the four plain files below are valid entries. Bound uncompressed
// bytes as well as ZIP metadata to avoid expanding an oversized archive.
func archiveLimit(name string) int64 {
	switch name {
	case hub.Database:
		return 8 << 30
	case configName:
		return 4 << 20
	case tokenName:
		return 4096
	case manifestName:
		return 32 << 10
	}
	return 0
}

func archiveDestination(home, archive string) error {
	if archive == "" || strings.ContainsAny(filepath.Base(archive), "\r\n\\") {
		return errors.New("invalid backup destination")
	}
	for _, name := range []string{archive, archive + ".sha256"} {
		if _, err := os.Lstat(name); err == nil {
			return errors.New("backup destination or checksum already exists")
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	target, err := os.Stat(filepath.Dir(archive))
	if err != nil {
		return err
	}
	dir, err := os.Stat(home)
	if err != nil {
		return err
	}
	if os.SameFile(target, dir) {
		base := strings.ToLower(filepath.Base(archive))
		if slices.Contains(installNames, base) || base == instance.RestoreJournal || base == "service.log" ||
			base == "instance.lock" || base == ".backup.lock" {
			return errors.New("backup must not interfere with managed installation files")
		}
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func copyHashed(ctx context.Context, dst io.Writer, src io.Reader, limit int64) (string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), contextReader{ctx, io.LimitReader(src, limit+1)})
	if err != nil {
		return "", err
	}
	if n > limit {
		return "", errors.New("backup file too large")
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashFile(ctx context.Context, path string, dst io.Writer, limit int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return copyHashed(ctx, dst, f, limit)
}

func entry(w *zip.Writer, name string, stamp time.Time) (io.Writer, error) {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: stamp}
	h.SetMode(0600)
	return w.CreateHeader(h)
}

func pack(ctx context.Context, stage, archive string) error {
	payload := filepath.Join(stage, "snapshot.zip")
	f, err := os.OpenFile(payload, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	full := sha256.New()
	w := zip.NewWriter(io.MultiWriter(f, full))
	m := manifest{Format: backupFormat, Schema: hub.Schema, Created: time.Now().UTC(), SHA256: map[string]string{}}
	for _, name := range snapshotNames {
		dst, err := entry(w, name, m.Created)
		if err != nil {
			return err
		}
		sum, err := hashFile(ctx, filepath.Join(stage, name), dst, archiveLimit(name))
		if err != nil {
			return err
		}
		m.SHA256[name] = sum
	}
	dst, err := entry(w, manifestName, m.Created)
	if err != nil {
		return err
	}
	if err = json.NewEncoder(dst).Encode(m); err != nil {
		return err
	}
	if err = w.Close(); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	checksum := fmt.Sprintf("%x  %s\n", full.Sum(nil), filepath.Base(archive))
	sidecar := payload + ".sha256"
	if err = instance.WriteFile(sidecar, []byte(checksum)); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	// Both files are staged in the output filesystem. Hard links publish
	// complete bytes without ever replacing a concurrently created path.
	if err = os.Link(sidecar, archive+".sha256"); err != nil {
		return err
	}
	if err = os.Link(payload, archive); err != nil {
		st, _ := os.Lstat(sidecar)
		dst, _ := os.Lstat(archive + ".sha256")
		if st != nil && dst != nil && os.SameFile(st, dst) {
			os.Remove(archive + ".sha256")
		}
		return err
	}
	return syncDirectory(filepath.Dir(archive))
}

func privateArchive(name string, limit int64) (*os.File, int64, error) {
	st, err := os.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > limit || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, 0, errors.New("expected a private regular backup file (0600) within size limits")
	}
	f, err := os.Open(name)
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil || !os.SameFile(st, info) {
		f.Close()
		return nil, 0, errors.New("backup file changed while opening")
	}
	return f, info.Size(), nil
}

func checkedZIP(ctx context.Context, archive string, f *os.File, size int64) (*zip.Reader, error) {
	side, _, err := privateArchive(archive+".sha256", 4096)
	if err != nil {
		return nil, err
	}
	defer side.Close()
	data, err := io.ReadAll(io.LimitReader(side, 4097))
	if err != nil {
		return nil, err
	}
	sum, err := copyHashed(ctx, io.Discard, f, size)
	if err != nil {
		return nil, err
	}
	word, _, ok := strings.Cut(strings.TrimSpace(string(data)), "  ")
	if !ok || word != sum {
		return nil, errors.New("backup SHA256 mismatch")
	}
	z, err := zip.NewReader(f, size)
	if err != nil {
		return nil, err
	}
	if len(z.File) != len(snapshotNames)+1 {
		return nil, errors.New("missing or extra backup entries")
	}
	return z, nil
}

func restoreFile(ctx context.Context, dir string, entry *zip.File) (string, error) {
	in, err := entry.Open()
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(filepath.Join(dir, entry.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return "", err
	}
	defer out.Close()
	sum, err := copyHashed(ctx, out, in, archiveLimit(entry.Name))
	if err != nil {
		return "", err
	}
	if err = out.Sync(); err != nil {
		return "", err
	}
	return sum, out.Close()
}

func unpack(ctx context.Context, archive, dir string) error {
	f, size, err := privateArchive(archive, archiveLimit(hub.Database)+(64<<20))
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := checkedZIP(ctx, archive, f, size)
	if err != nil {
		return err
	}
	files := map[string]*zip.File{}
	for _, e := range z.File {
		maximum := archiveLimit(e.Name)
		if maximum == 0 || e.UncompressedSize64 > uint64(maximum) || !e.Mode().IsRegular() || files[e.Name] != nil {
			return errors.New("unexpected, duplicate or oversized backup entry")
		}
		files[e.Name] = e
	}
	metadata, err := files[manifestName].Open()
	if err != nil {
		return err
	}
	defer metadata.Close()
	data, err := io.ReadAll(io.LimitReader(metadata, archiveLimit(manifestName)+1))
	if err != nil {
		return err
	}
	var m manifest
	if json.Unmarshal(data, &m) != nil || m.Format != backupFormat || m.Schema != hub.Schema || m.Created.IsZero() || len(m.SHA256) != len(snapshotNames) {
		return errors.New("invalid or incompatible backup manifest")
	}
	for _, name := range snapshotNames {
		sum, err := restoreFile(ctx, dir, files[name])
		if err != nil {
			return err
		}
		if sum != m.SHA256[name] {
			return fmt.Errorf("backup entry checksum mismatch for %s", name)
		}
	}
	return syncDirectory(dir)
}
