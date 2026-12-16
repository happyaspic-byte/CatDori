package maintenance

import (
	"context"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gofrs/flock"
)

const (
	updateLimit = 512 << 20
	commandPath = "github.com/happyaspic-byte/CatDori/cmd/catdori"
)

type updateSource struct {
	io.ReadCloser
	size   int64
	digest string
}

// Update installs a verified release or a local build pinned by SHA-256. The
// caller stops the Hub and holds the data directory lock. A second lock guards
// installations shared between more than one data directory.
func Update(ctx context.Context, executable, version, sourceFile, sha256 string) error {
	return update(ctx, executable, version, sourceFile, sha256, releaseClient(nil))
}

// Rollback restores the last verified binary paired with this exact executable.
// It never downloads code or restores application data.
func Rollback(executable string) error {
	return replaceCLI(context.Background(), executable, nil)
}

func validDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func openUpdateFile(path string) (*os.File, os.FileInfo, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("expected a regular file, not a link or device at %s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil || !os.SameFile(before, st) {
		f.Close()
		return nil, nil, errors.New("file changed while opening")
	}
	return f, st, nil
}

func localUpdate(path, digest string) (updateSource, error) {
	f, st, err := openUpdateFile(path)
	if err != nil {
		return updateSource{}, err
	}
	return updateSource{f, st.Size(), digest}, nil
}

// A rollback record is the previous SHA-256, a newline and the previous
// executable. Keying by the new digest means a crash before rename cannot
// overwrite the current version's rollback record.
func previousUpdate(path string) (updateSource, error) {
	f, st, err := openUpdateFile(path)
	if err != nil {
		return updateSource{}, fmt.Errorf("no rollback available for this build: %w", err)
	}
	var header [65]byte
	_, err = io.ReadFull(f, header[:])
	digest := string(header[:64])
	if err != nil || header[64] != '\n' || !validDigest(digest) ||
		runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		f.Close()
		return updateSource{}, errors.New("invalid rollback record or unsafe permissions")
	}
	return updateSource{f, st.Size() - 65, digest}, nil
}

func updateLock(path string) (*flock.Flock, error) {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("update directory must be private (0700) and not a link")
	}
	lock := filepath.Join(path, "lock")
	if st, err := os.Lstat(lock); err == nil && !st.Mode().IsRegular() {
		return nil, errors.New("invalid update lock file")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	l := flock.New(lock)
	ok, err := l.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("another CatDori update or rollback is running")
	}
	return l, nil
}

// inspectCLI checks bytes on disk, never running a candidate during validation.
// Build metadata catches wrong programs and platforms. Authenticity still
// depends on the release origin or the checksum supplied by the operator.
func inspectCLI(f *os.File, expected string) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, updateLimit+1))
	if err != nil {
		return "", err
	}
	digest := hex.EncodeToString(h.Sum(nil))
	if n == 0 || n > updateLimit || expected != "" && !strings.EqualFold(expected, digest) {
		return "", errors.New("invalid executable size or SHA-256 mismatch")
	}
	info, err := buildinfo.Read(f)
	if err != nil || info.Path != commandPath {
		return "", errors.New("expected a CatDori Go executable")
	}
	settings := make(map[string]string)
	for _, setting := range info.Settings {
		settings[setting.Key] = setting.Value
	}
	if settings["GOOS"] != runtime.GOOS || settings["GOARCH"] != runtime.GOARCH {
		return "", fmt.Errorf("expected a %s/%s executable", runtime.GOOS, runtime.GOARCH)
	}
	return digest, nil
}

func stageCLI(dir string, source updateSource, mode os.FileMode) (string, error) {
	defer source.Close()
	if source.size <= 0 || source.size > updateLimit || !validDigest(source.digest) {
		return "", errors.New("invalid binary size or SHA-256")
	}
	out, err := os.CreateTemp(dir, ".candidate-*")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(out.Name())
		}
	}()
	n, err := io.Copy(out, io.LimitReader(source, source.size+1))
	if err != nil {
		return "", err
	}
	if n != source.size {
		return "", errors.New("binary size does not match advertised length")
	}
	if _, err := inspectCLI(out, source.digest); err != nil {
		return "", err
	}
	if err := out.Chmod(mode.Perm()); err != nil {
		return "", err
	}
	if err := out.Sync(); err != nil {
		return "", err
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	ok = true
	return out.Name(), nil
}

func savePrevious(path string, old *os.File, digest string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".previous-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if _, err := io.WriteString(f, digest+"\n"); err != nil {
		return err
	}
	if _, err := old.Seek(0, io.SeekStart); err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(old, updateLimit+1)); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != digest {
		return errors.New("installed binary changed during update")
	}
	if err := f.Sync(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func replaceCLI(ctx context.Context, executable string, load func() (updateSource, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(executable) {
		return errors.New("expected absolute executable path")
	}
	parent := filepath.Dir(executable)
	st, err := os.Stat(parent)
	if err != nil || !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0002 != 0 {
		return errors.New("install CatDori in a trusted, non-public directory")
	}
	dir := filepath.Join(parent, "."+filepath.Base(executable)+".updates")
	l, err := updateLock(dir)
	if err != nil {
		return err
	}
	defer l.Unlock()
	old, current, err := openUpdateFile(executable)
	if err != nil {
		return err
	}
	defer old.Close()
	if runtime.GOOS != "windows" && (current.Mode().Perm()&0122 != 0100 || current.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0) {
		return errors.New("unsafe installed executable permissions")
	}
	before, err := inspectCLI(old, "")
	if err != nil {
		return fmt.Errorf("installed binary: %w", err)
	}
	previous := filepath.Join(dir, before+".rollback")
	rollback := load == nil
	if rollback {
		load = func() (updateSource, error) { return previousUpdate(previous) }
	}
	source, err := load()
	if err != nil {
		return err
	}
	candidate, err := stageCLI(dir, source, current.Mode())
	if err != nil {
		return err
	}
	defer os.Remove(candidate)
	after := strings.ToLower(source.digest)
	if err := ctx.Err(); err != nil {
		return err
	}
	if before == after {
		return nil // A repeated install must retain the earlier rollback.
	}
	if !rollback {
		if err := savePrevious(filepath.Join(dir, after+".rollback"), old, before); err != nil {
			return fmt.Errorf("save previous executable: %w", err)
		}
	}
	if err := old.Close(); err != nil {
		return err
	}
	if err := syncDirectory(dir); err != nil {
		return err
	}
	if err := syncDirectory(parent); err != nil {
		return err
	}
	st, err = os.Lstat(executable)
	if err != nil || !os.SameFile(current, st) || current.Size() != st.Size() || !current.ModTime().Equal(st.ModTime()) {
		return errors.New("installed binary changed during update")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// One same-filesystem replacement. Never unlink a running executable
	// first, even on platforms that may deny replacement while it is open.
	if err := os.Rename(candidate, executable); err != nil {
		return fmt.Errorf("replace executable: %w", err)
	}
	if err := syncDirectory(parent); err != nil {
		return fmt.Errorf("executable replaced but directory sync failed: %w", err)
	}
	if err := os.Remove(previous); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("executable replaced but old rollback cleanup failed: %w", err)
	}
	return syncDirectory(dir)
}
