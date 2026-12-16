// Package maintenance implements offline changes and consistent live snapshots.
package maintenance

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

const (
	configName   = "config.json"
	tokenName    = "admin.token"
	backupFormat = 1
)

var snapshotNames = []string{configName, tokenName, hub.Database}

// Concurrent snapshots are unnecessary and a snapshot must never observe
// files during a restore. Separate this lock from the running daemon lock.
func backupLock(home string) (*flock.Flock, error) {
	if err := instance.CheckDir(home); err != nil {
		return nil, err
	}
	path := filepath.Join(home, ".backup.lock")
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid backup lock file")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	lock := flock.New(path)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("backup or restore already in progress")
	}
	return lock, nil
}

func snapshotSettings(home string) (map[string][]byte, error) {
	c, err := instance.Load(home)
	if err != nil {
		return nil, err
	}
	result := map[string][]byte{}
	for _, name := range []string{configName, tokenName} {
		data, err := instance.ReadPrivate(filepath.Join(home, name))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > archiveLimit(name) {
			return nil, errors.New("private settings file too large")
		}
		result[name] = data
	}
	a, ok := c.Authenticate(strings.TrimSpace(string(result[tokenName])))
	if !ok || a.Role != "admin" {
		return nil, errors.New("admin.token does not authenticate the administrator")
	}
	return result, nil
}

// SQLite can access sidecars even on a read-only connection. Check them
// before opening, and do not mistake an orphaned WAL for a fresh install.
func checkSidecars(dir string, hasDB bool) error {
	for _, name := range sidecars {
		st, err := os.Lstat(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !hasDB || !st.Mode().IsRegular() {
			return fmt.Errorf("orphaned or invalid SQLite sidecar %s", name)
		}
	}
	return nil
}

func dbFile(path, mode string) (*sql.DB, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, errors.New("expected a regular hub database")
	}
	if err := checkSidecars(filepath.Dir(path), true); err != nil {
		return nil, err
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String()+"?mode="+mode+"&_pragma=busy_timeout(5000)&_pragma=trusted_schema(OFF)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

func checkSnapshot(ctx context.Context, dir string) error {
	db, err := dbFile(filepath.Join(dir, hub.Database), "ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var schema int
	if err = db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&schema); err != nil {
		return err
	}
	if schema != hub.Schema {
		return fmt.Errorf("unexpected database schema %d, expected %d", schema, hub.Schema)
	}
	var integrity string
	if err = db.QueryRowContext(ctx, "PRAGMA integrity_check(1)").Scan(&integrity); err != nil {
		return err
	}
	if integrity != "ok" {
		return errors.New("database integrity check failed")
	}
	var active bool
	err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM records WHERE kind='active')`).Scan(&active)
	if err != nil {
		return err
	}
	if active {
		return errors.New("active dispatch found. Resolve all worker attempts before backup or restore")
	}
	return nil
}

// VACUUM INTO gives one consistent image including committed WAL frames. Never
// package a running database by copying the main file or its live sidecars.
func snapshotDB(ctx context.Context, home, stage string) error {
	src := filepath.Join(home, hub.Database)
	dest := filepath.Join(stage, hub.Database)
	if _, err := os.Lstat(src); os.IsNotExist(err) {
		// A fresh setup can be backed up before the hub's first launch.
		l, err := instance.Lock(home)
		if err != nil {
			return err
		}
		defer l.Unlock()
		if _, err := os.Lstat(src); !os.IsNotExist(err) {
			return errors.New("database appeared during backup. Retry the backup")
		}
		if err = checkSidecars(home, false); err != nil {
			return err
		}
		db, err := hub.OpenDB(ctx, stage)
		if err != nil {
			return err
		}
		if err = db.Close(); err != nil {
			return err
		}
	} else {
		db, err := dbFile(src, "ro")
		if err != nil {
			return err
		}
		_, err = db.ExecContext(ctx, "VACUUM INTO ?", dest)
		closeErr := db.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if err := os.Chmod(dest, 0600); err != nil {
		return err
	}
	return checkSnapshot(ctx, stage)
}

// Backup writes a private ZIP and a matching .sha256 sidecar, without
// overwriting any existing destination. The archive contains secrets.
func Backup(ctx context.Context, home, archive string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	lock, err := backupLock(home)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	if err = archiveDestination(home, archive); err != nil {
		return err
	}
	settings, err := snapshotSettings(home)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(archive), ".catdori-snapshot-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	abs, err := filepath.Abs(stage)
	if err != nil {
		return err
	}
	if err = snapshotDB(ctx, home, abs); err != nil {
		return err
	}
	current, err := snapshotSettings(home)
	if err != nil {
		return err
	}
	for name, data := range settings {
		if !bytes.Equal(data, current[name]) {
			return errors.New("configuration changed during snapshot. Retry the backup")
		}
		if err = instance.WriteFile(filepath.Join(stage, name), data); err != nil {
			return err
		}
	}
	return pack(ctx, stage, archive)
}

// Freeze the staged image before installation. The older snapshot may predate
// an external side effect. Dispatch must remain disabled until reconciled.
func freeze(ctx context.Context, dir string) error {
	db, err := dbFile(filepath.Join(dir, hub.Database), "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	var mode string
	if err = db.QueryRowContext(ctx, "PRAGMA journal_mode=DELETE").Scan(&mode); err != nil {
		return err
	}
	if !strings.EqualFold(mode, "delete") {
		return errors.New("cannot checkpoint restored database")
	}
	_, err = db.ExecContext(ctx, `INSERT INTO records(kind,id,parent,data)
		VALUES ('restore','review','','{"pending":true}')
		ON CONFLICT(kind,id) DO UPDATE SET data=excluded.data`)
	return err
}

// Restore replaces only the three hub files and removes stale SQLite sidecars
// under an exclusive lock. Verify everything before touching the installation.
func Restore(ctx context.Context, home, archive string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !filepath.IsAbs(home) || filepath.Dir(home) == home {
		return errors.New("use an absolute private data directory")
	}
	if err := os.MkdirAll(home, 0700); err != nil {
		return err
	}
	instanceLock, err := instance.Lock(home)
	if err != nil {
		return err
	}
	defer instanceLock.Unlock()
	lock, err := backupLock(home)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	// Complete rollback first, even if the supplied archive is now absent.
	if err = recoverRestore(home); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(home, ".pending-restore-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	next := filepath.Join(stage, "new")
	if err = os.Mkdir(next, 0700); err != nil {
		return err
	}
	if err = unpack(ctx, archive, next); err != nil {
		return err
	}
	if _, err = snapshotSettings(next); err != nil {
		return err
	}
	if err = checkSnapshot(ctx, next); err != nil {
		return err
	}
	if err = freeze(ctx, next); err != nil {
		return err
	}
	if err = checkSnapshot(ctx, next); err != nil {
		return err
	}
	if _, err = os.Lstat(filepath.Join(home, hub.Database)); !os.IsNotExist(err) {
		if err = checkSnapshot(ctx, home); err != nil {
			return fmt.Errorf("current hub: %w", err)
		}
	} else if err = checkSidecars(home, false); err != nil {
		return err
	}
	return installSnapshot(ctx, home, stage)
}

// Unfreeze acknowledges review of a restored image. Only a stopped
// installation may change that decision.
func Unfreeze(ctx context.Context, home string) error {
	lock, err := instance.Lock(home)
	if err != nil {
		return err
	}
	defer lock.Unlock()
	maintenance, err := backupLock(home)
	if err != nil {
		return err
	}
	defer maintenance.Unlock()
	if _, err = snapshotSettings(home); err != nil {
		return err
	}
	if err = checkSnapshot(ctx, home); err != nil {
		return err
	}
	db, err := dbFile(filepath.Join(home, hub.Database), "rw")
	if err != nil {
		return err
	}
	defer db.Close()
	result, err := db.ExecContext(ctx, "DELETE FROM records WHERE kind='restore' AND id='review'")
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("no pending restore to activate")
	}
	return nil
}

func syncDirectory(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
