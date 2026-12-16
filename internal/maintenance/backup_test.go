package maintenance

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

func backupOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func backupHome(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "CatDori user's setup #1")
	backupOK(t, instance.Init(dir, "127.0.0.1:2999"))
	return dir
}

func testHubDB(t *testing.T, dir string) *sql.DB {
	t.Helper()
	db, err := hub.OpenDB(t.Context(), dir)
	backupOK(t, err)
	t.Cleanup(func() { db.Close() })
	return db
}

func testRecord(t *testing.T, db *sql.DB, kind, value string) {
	t.Helper()
	_, err := db.Exec(`INSERT OR REPLACE INTO records(kind,id,parent,data) VALUES(?, 'one', '', json_object('value',?))`, kind, value)
	backupOK(t, err)
}

func backupRead(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	backupOK(t, err)
	return b
}

func TestBackupWALAndOfflineActivation(t *testing.T) {
	home, ctx := backupHome(t), t.Context()
	archive := filepath.Join(t.TempDir(), "snap 01.zip")
	cfg, err := instance.Load(home)
	backupOK(t, err)
	cfg.OMP = "custom-omp"
	backupOK(t, instance.Save(home, cfg))
	original := backupRead(t, filepath.Join(home, tokenName))
	lock, err := instance.Lock(home)
	backupOK(t, err)
	defer lock.Unlock()
	db := testHubDB(t, home)
	_, err = db.Exec("PRAGMA wal_autocheckpoint=0")
	backupOK(t, err)
	testRecord(t, db, "task", "at-snapshot")
	if st, err := os.Stat(filepath.Join(home, hub.Database+"-wal")); err != nil || st.Size() == 0 {
		t.Fatal("expected data in WAL")
	}
	backupOK(t, Backup(ctx, home, archive))
	if Backup(ctx, home, archive) == nil {
		t.Fatal("overwrote existing archive")
	}
	if Restore(ctx, home, archive) == nil {
		t.Fatal("restored a running hub")
	}
	testRecord(t, db, "task", "after-snapshot")
	backupOK(t, db.Close())
	backupOK(t, lock.Unlock())
	for _, name := range []string{archive, archive + ".sha256"} {
		if st, err := os.Stat(name); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0600 {
			t.Fatal("insecure backup permissions")
		}
	}
	// Changing admin credentials after the backup must not leave a mixed pair.
	newToken := instance.Token()
	cfg.Users[0].Digest = instance.Digest(newToken)
	cfg.OMP = "changed-omp"
	backupOK(t, instance.Save(home, cfg))
	backupOK(t, instance.WriteFile(filepath.Join(home, tokenName), []byte(newToken)))
	extra := filepath.Join(home, "worker-receipt")
	backupOK(t, os.WriteFile(extra, []byte("preserve"), 0600))
	backupOK(t, Restore(ctx, home, archive))
	if !bytes.Equal(backupRead(t, filepath.Join(home, tokenName)), original) || string(backupRead(t, extra)) != "preserve" {
		t.Fatal("restore touched wrong data")
	}
	restored, err := instance.Load(home)
	backupOK(t, err)
	if restored.OMP != "custom-omp" {
		t.Fatal("configuration did not roll back")
	}
	db = testHubDB(t, home)
	var value string
	backupOK(t, db.QueryRow("SELECT json_extract(data, '$.value') FROM records WHERE kind='task'").Scan(&value))
	if value != "at-snapshot" {
		t.Fatalf("restored %q", value)
	}
	var pending bool
	backupOK(t, db.QueryRow("SELECT json_extract(data, '$.pending') FROM records WHERE kind='restore' AND id='review'").Scan(&pending))
	if !pending {
		t.Fatal("restored dispatch enabled without review")
	}
	backupOK(t, db.Close())
	lock, err = instance.Lock(home)
	backupOK(t, err)
	if Unfreeze(ctx, home) == nil {
		t.Fatal("activated while running")
	}
	backupOK(t, lock.Unlock())
	backupOK(t, Unfreeze(ctx, home))
	if Unfreeze(ctx, home) == nil {
		t.Fatal("activated twice")
	}
}

func TestBackupActiveDispatchRejected(t *testing.T) {
	ctx, home := t.Context(), backupHome(t)
	db := testHubDB(t, home)
	testRecord(t, db, "active", "attempt")
	path := filepath.Join(t.TempDir(), "live.zip")
	if err := Backup(ctx, home, path); err == nil || !strings.Contains(err.Error(), "active dispatch") {
		t.Fatalf("active dispatch not detected: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("rejected archive published")
	}
	backupOK(t, db.Close())
	fresh := backupHome(t)
	backupOK(t, Backup(ctx, fresh, path))
	if err := Restore(ctx, home, path); err == nil || !strings.Contains(err.Error(), "active dispatch") {
		t.Fatalf("active target not detected: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "clean")
	backupOK(t, Restore(ctx, empty, path))
	backupOK(t, Unfreeze(ctx, empty))
}

func TestRestoreCorruptionRejectedBeforeReplacement(t *testing.T) {
	ctx, home := t.Context(), backupHome(t)
	db := testHubDB(t, home)
	testRecord(t, db, "task", "current")
	backupOK(t, db.Close())
	archive := filepath.Join(t.TempDir(), "archive.zip")
	backupOK(t, Backup(ctx, home, archive))
	before := backupRead(t, filepath.Join(home, hub.Database))
	raw := backupRead(t, archive)
	raw[100] ^= 0x40
	backupOK(t, os.WriteFile(archive, raw, 0600))
	if err := Restore(ctx, home, archive); err == nil || !strings.Contains(err.Error(), "SHA256 mismatch") {
		t.Fatalf("corruption not rejected: %v", err)
	}
	resign := func(raw []byte) {
		backupOK(t, os.WriteFile(archive, raw, 0600))
		backupOK(t, os.WriteFile(archive+".sha256", []byte(fmt.Sprintf("%x  archive.zip\n", sha256.Sum256(raw))), 0600))
	}
	resign(raw)
	if Restore(ctx, home, archive) == nil {
		t.Fatal("corrupt entry accepted with valid outer checksum")
	}
	var malicious bytes.Buffer
	w := zip.NewWriter(&malicious)
	for _, name := range []string{configName, tokenName, "../outside", manifestName} {
		_, err := w.Create(name)
		backupOK(t, err)
	}
	backupOK(t, w.Close())
	resign(malicious.Bytes())
	if Restore(ctx, home, archive) == nil {
		t.Fatal("unexpected path accepted")
	}
	if _, err := os.Stat(filepath.Join(home, "outside")); !os.IsNotExist(err) {
		t.Fatal("archive escaped")
	}
	if !bytes.Equal(before, backupRead(t, filepath.Join(home, hub.Database))) {
		t.Fatal("damaged backup replaced database")
	}
}

// Simulate interruption immediately after the first rename and sidecar
// removal. The next restore must recover the original state before it can
// even examine the archive supplied on retry.
func TestRestoreJournalRecovery(t *testing.T) {
	home, ctx := backupHome(t), t.Context()
	prev := backupRead(t, filepath.Join(home, configName))
	wal := filepath.Join(home, hub.Database+"-wal")
	backupOK(t, os.WriteFile(wal, []byte("old WAL"), 0600))
	stage, err := os.MkdirTemp(home, ".pending-restore-*")
	backupOK(t, err)
	next := filepath.Join(stage, "new")
	backupOK(t, os.Mkdir(next, 0700))
	for _, name := range snapshotNames {
		backupOK(t, os.WriteFile(filepath.Join(next, name), []byte("staged"), 0600))
	}
	backupOK(t, prepareJournal(ctx, home, stage))
	journal := filepath.Join(home, instance.RestoreJournal)
	backupOK(t, os.Rename(stage, journal))
	backupOK(t, os.Remove(wal))
	for _, name := range []string{configName, hub.Database} {
		backupOK(t, os.Rename(filepath.Join(journal, "new", name), filepath.Join(home, name)))
	}
	if _, err := instance.Load(home); err == nil || !strings.Contains(err.Error(), "interrupted") {
		t.Fatalf("unguarded startup: %v", err)
	}
	if err := Restore(ctx, home, filepath.Join(t.TempDir(), "missing.zip")); err == nil {
		t.Fatal("accepted missing archive")
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("restore journal not retired")
	}
	if _, err := os.Stat(filepath.Join(home, hub.Database)); !os.IsNotExist(err) {
		t.Fatal("uncommitted database survived rollback")
	}
	if !bytes.Equal(prev, backupRead(t, filepath.Join(home, configName))) || string(backupRead(t, wal)) != "old WAL" {
		t.Fatal("rollback did not restore original state")
	}
	_, err = instance.Load(home)
	backupOK(t, err)
}

func TestBackupPermissionsAndCancellation(t *testing.T) {
	home, ctx := backupHome(t), t.Context()
	archive := filepath.Join(t.TempDir(), "backup.zip")
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if Backup(canceled, home, archive) == nil || Restore(canceled, home, archive) == nil {
		t.Fatal("ignored cancellation")
	}
	backupOK(t, Backup(ctx, home, archive))
	if runtime.GOOS != "windows" {
		backupOK(t, os.Chmod(archive, 0644))
		if Restore(ctx, home, archive) == nil {
			t.Fatal("accepted world-readable credentials")
		}
		backupOK(t, os.Chmod(archive, 0600))
		link := filepath.Join(home, hub.Database)
		backupOK(t, os.Symlink(archive, link))
		if Restore(ctx, home, archive) == nil {
			t.Fatal("followed database symlink")
		}
	}
	backupOK(t, instance.WriteFile(filepath.Join(home, tokenName), []byte(instance.Token())))
	if Backup(ctx, home, archive+".bad") == nil {
		t.Fatal("accepted wrong admin token")
	}
}

func TestBackupManagedPathsAndSidecars(t *testing.T) {
	ctx, home := t.Context(), backupHome(t)
	for _, name := range []string{"service.log", hub.Database + "-wal", instance.RestoreJournal} {
		if Backup(ctx, home, filepath.Join(home, name)) == nil {
			t.Fatalf("accepted managed destination %s", name)
		}
	}
	archive := filepath.Join(t.TempDir(), "saved.zip")
	backupOK(t, Backup(ctx, home, archive))
	reject := func() {
		t.Helper()
		if err := Backup(ctx, home, archive+".new"); err == nil || !strings.Contains(err.Error(), "sidecar") {
			t.Fatalf("backup ignored unsafe sidecar: %v", err)
		}
		if err := Restore(ctx, home, archive); err == nil || !strings.Contains(err.Error(), "sidecar") {
			t.Fatalf("restore ignored unsafe sidecar: %v", err)
		}
	}
	wal := filepath.Join(home, hub.Database+"-wal")
	backupOK(t, os.WriteFile(wal, []byte("orphan"), 0600))
	reject()
	if string(backupRead(t, wal)) != "orphan" {
		t.Fatal("orphan changed")
	}
	backupOK(t, os.Remove(wal))
	if runtime.GOOS != "windows" {
		db := testHubDB(t, home)
		backupOK(t, db.Close())
		backupOK(t, os.Symlink(archive, wal))
		reject()
	}
}
