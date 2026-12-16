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
	"regexp"
	"runtime"
	"strings"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/hub"
)

const (
	updateLimit = 512 << 20
	commandPath = "github.com/happyaspic-byte/CatDori/cmd/catdori"
	// InstallMarker is the receipt written next to an install.sh binary.
	InstallMarker = "catdori-install-v1\n"
)

type updateSource struct {
	io.ReadCloser
	size   int64
	digest string
}

// CheckIdle is safe to run before stopping a live hub. Repeat it under the
// instance lock before replacing the executable to catch newly admitted work.
func CheckIdle(ctx context.Context, home string) error {
	db, err := dbFile(filepath.Join(home, hub.Database), "ro")
	if os.IsNotExist(err) {
		return checkSidecars(home, false)
	}
	if err != nil {
		return err
	}
	defer db.Close()
	var schema int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	if schema != hub.Schema {
		return fmt.Errorf("unsupported database schema %d (want %d)", schema, hub.Schema)
	}
	var active bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM records WHERE kind='active')").Scan(&active); err != nil {
		return err
	}
	if active {
		return errors.New("active worker attempts; reconcile them before maintenance")
	}
	return nil
}

// Update installs a verified release or a local build pinned by SHA-256. The
// caller stops the Hub and holds the data directory lock. A second lock guards
// installations shared between more than one data directory.
func Update(ctx context.Context, executable, version, sourceFile, sha256 string) error {
	p, err := PrepareUpdate(ctx, executable, version, sourceFile, sha256)
	if err != nil {
		return err
	}
	err = p.Apply(ctx)
	return errors.Join(err, p.Close())
}

// PrepareUpdate verifies and stages an update without interrupting the Hub.
// Always call Close, including on an unchanged build. Stop the Hub and obtain
// its instance lock before calling Apply.
func PrepareUpdate(ctx context.Context, executable, version, sourceFile, sha256 string) (*PreparedUpdate, error) {
	return prepareUpdate(ctx, executable, version, sourceFile, sha256, releaseClient(nil))
}

// PrepareRollback verifies the saved binary before the caller stops the hub.
// As with PrepareUpdate, the caller must close the returned installation lock.
func PrepareRollback(ctx context.Context, executable string) (*PreparedUpdate, error) {
	return prepareCLI(ctx, executable, nil)
}

// Rollback restores the last verified binary paired with this exact executable.
// It never downloads code or restores application data.
func Rollback(executable string) error {
	ctx := context.Background()
	p, err := PrepareRollback(ctx, executable)
	if err != nil {
		return err
	}
	err = p.Apply(ctx)
	return errors.Join(err, p.Close())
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

func installationState(executable string) string {
	return filepath.Join(filepath.Dir(executable), "."+filepath.Base(executable)+".updates")
}

// LockInstallation serializes upgrades, rollbacks and removal across all
// data directories sharing one binary. The caller must release the lock.
func LockInstallation(executable string) (*flock.Flock, error) {
	if !filepath.IsAbs(executable) {
		return nil, errors.New("expected absolute executable path")
	}
	parent := filepath.Dir(executable)
	st, err := os.Stat(parent)
	if err != nil || !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0002 != 0 {
		return nil, errors.New("install CatDori in a trusted, non-public directory")
	}
	return updateLock(installationState(executable))
}

func updateLock(path string) (*flock.Flock, error) {
	l, err := installationLockFile(path, "lock")
	if err != nil {
		return nil, err
	}
	ok, err := l.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("another CatDori update or rollback is running")
	}
	return l, nil
}

func installationLockFile(path, name string) (*flock.Flock, error) {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	st, err := os.Lstat(path)
	if err != nil || !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return nil, errors.New("update directory must be private (0700) and not a link")
	}
	lock := filepath.Join(path, name)
	if st, err := os.Lstat(lock); err == nil && !st.Mode().IsRegular() {
		return nil, errors.New("invalid update lock file")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return flock.New(lock), nil
}

// LockHub shares an installed executable across homes for the lifetime of a
// serving hub. A standalone binary does not require a writable installation.
func LockHub(executable string) (*flock.Flock, error) {
	return installationUse(executable, true)
}

// LockReplacement is separate from the update preparation lock. Hold it
// only around replacement/removal, never while waiting for a hub to restart.
func LockReplacement(executable string) (*flock.Flock, error) {
	return installationUse(executable, false)
}

func installationUse(executable string, shared bool) (*flock.Flock, error) {
	dir := installationState(executable)
	path := executable + ".installed"
	marker, err := os.Lstat(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	installed := false
	if err == nil && marker.Mode().IsRegular() && marker.Size() == int64(len(InstallMarker)) {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		installed = string(data) == InstallMarker
	}
	if !installed {
		// During removal the marker can disappear before the binary. An
		// existing use lock must still be honored in that interval.
		if _, e := os.Lstat(filepath.Join(dir, "running")); os.IsNotExist(e) {
			return nil, nil
		} else if e != nil {
			return nil, e
		}
	}
	before, err := os.Stat(executable)
	if err != nil {
		return nil, err
	}
	l, err := installationLockFile(dir, "running")
	if err != nil {
		return nil, err
	}
	try := l.TryLock
	if shared {
		try = l.TryRLock
	}
	ok, err := try()
	if err != nil {
		return nil, err
	}
	if !ok {
		if shared {
			return nil, errors.New("installation maintenance in progress; retry startup after it finishes")
		}
		return nil, errors.New("another hub uses this installation; stop it with its own --home first")
	}
	if current, e := os.Stat(executable); e != nil || !os.SameFile(before, current) {
		l.Unlock()
		return nil, errors.New("installation changed while acquiring its use lock")
	}
	if !installed {
		// A standalone binary can reuse the path after removal.
		return nil, l.Unlock()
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

// PreparedUpdate owns a private staged file and an exclusive installation lock.
// Use it in one goroutine. Close releases both, including after failed Apply.
type PreparedUpdate struct {
	executable, dir, candidate string
	before, after              string
	current                    os.FileInfo
	lock                       *flock.Flock
	rollback                   bool
}

// Changed reports whether installing the verified candidate would change bytes.
func (p *PreparedUpdate) Changed() bool { return p.before != p.after }

func (p *PreparedUpdate) record(digest string) string {
	return filepath.Join(p.dir, digest+".rollback")
}

// Close is idempotent. Release this lock before attempting another update or rollback.
func (p *PreparedUpdate) Close() error {
	if p.lock == nil {
		return nil
	}
	var err error
	if p.candidate != "" {
		err = os.Remove(p.candidate)
		if os.IsNotExist(err) {
			err = nil
		}
	}
	unlock := p.lock.Unlock()
	p.lock = nil
	return errors.Join(err, unlock)
}

var updateFileName = regexp.MustCompile(`^(\.(candidate|previous)-[0-9]{1,10}|[0-9a-f]{64}\.rollback)$`)

// A crash may leave a stage or a superseded backup. The active digest is the
// recovery boundary. Discard only known regular files under the exclusive lock.
func (p *PreparedUpdate) prune() error {
	files, err := os.ReadDir(p.dir)
	if err != nil {
		return err
	}
	for _, f := range files {
		if !updateFileName.MatchString(f.Name()) {
			continue
		}
		if !f.Type().IsRegular() {
			return errors.New("unexpected link or directory in update state")
		}
		path := filepath.Join(p.dir, f.Name())
		if path != p.candidate && path != p.record(p.before) {
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func prepareCLI(ctx context.Context, executable string, load func() (updateSource, error)) (*PreparedUpdate, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir := installationState(executable)
	lock, err := LockInstallation(executable)
	if err != nil {
		return nil, err
	}
	p := &PreparedUpdate{executable: executable, dir: dir, lock: lock, rollback: load == nil}
	ready := false
	defer func() {
		if !ready {
			p.Close()
		}
	}()
	old, current, err := openUpdateFile(executable)
	if err != nil {
		return nil, err
	}
	defer old.Close()
	if runtime.GOOS != "windows" && (current.Mode().Perm()&0122 != 0100 || current.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0) {
		return nil, errors.New("unsafe installed executable permissions")
	}
	p.current = current
	p.before, err = inspectCLI(old, "")
	if err != nil {
		return nil, fmt.Errorf("installed binary: %w", err)
	}
	if p.rollback {
		load = func() (updateSource, error) { return previousUpdate(p.record(p.before)) }
	}
	source, err := load()
	if err != nil {
		return nil, err
	}
	p.candidate, err = stageCLI(dir, source, current.Mode())
	if err != nil {
		return nil, err
	}
	p.after = strings.ToLower(source.digest)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := checkUpdateFile(executable, current); err != nil {
		return nil, err
	}
	// Invalid sources or a missing recovery record must never cause pruning.
	if err := p.prune(); err != nil {
		return nil, err
	}
	ready = true
	return p, nil
}

func checkUpdateFile(path string, expected os.FileInfo) error {
	st, err := os.Lstat(path)
	if err != nil || !os.SameFile(expected, st) || expected.Mode() != st.Mode() || expected.Size() != st.Size() || !expected.ModTime().Equal(st.ModTime()) {
		return fmt.Errorf("binary changed during update: %s", path)
	}
	return nil
}

// Apply rechecks the staged bytes after the Hub has stopped. No network access
// is needed inside the service interruption window.
func (p *PreparedUpdate) Apply(ctx context.Context) error {
	if p.lock == nil || p.candidate == "" {
		return errors.New("update already closed or applied")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := checkUpdateFile(p.executable, p.current); err != nil {
		return err
	}
	if !p.Changed() {
		return nil // A repeated install must retain the earlier rollback.
	}
	use, err := LockReplacement(p.executable)
	if err != nil {
		return err
	}
	if use != nil {
		defer use.Unlock()
	}
	candidate, st, err := openUpdateFile(p.candidate)
	if err != nil {
		return err
	}
	_, err = inspectCLI(candidate, p.after)
	candidate.Close()
	if err != nil {
		return err
	}
	if st.Mode().Perm() != p.current.Mode().Perm() || st.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 {
		return errors.New("staged permissions changed during update")
	}
	if !p.rollback {
		old, current, err := openUpdateFile(p.executable)
		if err != nil {
			return err
		}
		if !os.SameFile(current, p.current) {
			old.Close()
			return errors.New("installed binary changed during update")
		}
		record := p.record(p.after)
		err = savePrevious(record, old, p.before)
		old.Close()
		if err != nil {
			return fmt.Errorf("save previous executable: %w", err)
		}
		defer func() {
			if p.candidate != "" {
				os.Remove(record)
			}
		}()
	}
	if err := syncDirectory(p.dir); err != nil {
		return err
	}
	parent := filepath.Dir(p.executable)
	if err := syncDirectory(parent); err != nil {
		return err
	}
	if err := checkUpdateFile(p.executable, p.current); err != nil {
		return err
	}
	if err := checkUpdateFile(p.candidate, st); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// One same-filesystem replacement. Never unlink a running executable
	// first, even on platforms that may deny replacement while it is open.
	if err := os.Rename(p.candidate, p.executable); err != nil {
		return fmt.Errorf("replace executable: %w", err)
	}
	p.candidate = ""
	if err := syncDirectory(parent); err != nil {
		return fmt.Errorf("executable replaced but directory sync failed: %w", err)
	}
	if err := os.Remove(p.record(p.before)); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("executable replaced but old rollback cleanup failed: %w", err)
	}
	if err := syncDirectory(p.dir); err != nil {
		return fmt.Errorf("executable replaced but update state sync failed: %w", err)
	}
	return nil
}
