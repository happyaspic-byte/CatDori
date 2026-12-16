package maintenance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

var sidecars = []string{hub.Database + "-wal", hub.Database + "-shm", hub.Database + "-journal"}
var installNames = slices.Concat(snapshotNames, sidecars)

// A transaction journal is also a startup fence. It contains a complete
// rollback image before any replacement, so interruption during either
// installation or rollback is recoverable by rerunning restore.
type restoreJournal struct {
	Version int
	Before  map[string]string
	After   map[string]string
}

func fileSum(ctx context.Context, path string) (string, error) {
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("expected regular file at %s", path)
	}
	return hashFile(ctx, path, io.Discard, st.Size())
}

func saveRollbackImage(ctx context.Context, src, dst string) error {
	// A hard link is enough because the hub is locked and all replacements
	// are renames. Fall back to a private copy where links are unavailable.
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if _, err = hashFile(ctx, src, out, st.Size()); err != nil {
		return err
	}
	if err = out.Sync(); err != nil {
		return err
	}
	return out.Close()
}

func prepareJournal(ctx context.Context, home, stage string) error {
	old := filepath.Join(stage, "old")
	if err := os.Mkdir(old, 0700); err != nil {
		return err
	}
	j := restoreJournal{Version: 1, Before: map[string]string{}, After: map[string]string{}}
	for _, name := range installNames {
		src := filepath.Join(home, name)
		before, err := fileSum(ctx, src)
		if err != nil {
			return err
		}
		j.Before[name] = before
		if before != "" {
			if err = saveRollbackImage(ctx, src, filepath.Join(old, name)); err != nil {
				return err
			}
		}
	}
	for _, name := range snapshotNames {
		after, err := fileSum(ctx, filepath.Join(stage, "new", name))
		if err != nil {
			return err
		}
		if after == "" {
			return fmt.Errorf("missing staged %s", name)
		}
		j.After[name] = after
	}
	b, err := json.Marshal(j)
	if err != nil {
		return err
	}
	if err = syncDirectory(old); err != nil {
		return err
	}
	if err = syncDirectory(filepath.Join(stage, "new")); err != nil {
		return err
	}
	return instance.WriteFile(filepath.Join(stage, "transaction.json"), b)
}

func installSnapshot(ctx context.Context, home, stage string) error {
	if err := prepareJournal(ctx, home, stage); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	journal := filepath.Join(home, instance.RestoreJournal)
	if err := os.Rename(stage, journal); err != nil {
		return err
	}
	install := func() error {
		if err := syncDirectory(home); err != nil {
			return err
		}
		for _, name := range sidecars {
			if err := os.Remove(filepath.Join(home, name)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		for _, name := range snapshotNames {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := os.Rename(filepath.Join(journal, "new", name), filepath.Join(home, name)); err != nil {
				return err
			}
		}
		if err := syncDirectory(home); err != nil {
			return err
		}
		return os.Rename(journal, stage)
	}
	if err := install(); err != nil {
		// Rollback cannot inherit a canceled request context.
		if recovery := recoverRestore(home); recovery != nil {
			return errors.Join(err, fmt.Errorf("restore rollback incomplete: %w", recovery))
		}
		return fmt.Errorf("restore rolled back: %w", err)
	}
	return syncDirectory(home)
}

func recoverRestore(home string) error {
	dir := filepath.Join(home, instance.RestoreJournal)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return nil
	}
	if err := instance.CheckDir(dir); err != nil {
		return err
	}
	for _, folder := range []string{"old", "new"} {
		if err := instance.CheckDir(filepath.Join(dir, folder)); err != nil {
			return err
		}
	}
	meta, err := instance.ReadPrivate(filepath.Join(dir, "transaction.json"))
	if err != nil {
		return err
	}
	var j restoreJournal
	if err = json.Unmarshal(meta, &j); err != nil || j.Version != 1 || len(j.Before) != len(installNames) || len(j.After) != len(snapshotNames) {
		return errors.New("invalid restore transaction. Preserve the directory and investigate")
	}
	var pending []string
	for _, name := range installNames {
		prev, exists := j.Before[name]
		next, planned := j.After[name]
		if !exists || planned != slices.Contains(snapshotNames, name) || (planned && len(next) != 64) {
			return errors.New("incomplete restore transaction")
		}
		have, err := fileSum(context.Background(), filepath.Join(home, name))
		if err != nil {
			return err
		}
		if have == prev {
			continue
		}
		if have != "" && have != next {
			return fmt.Errorf("refusing to overwrite changed %s during rollback", name)
		}
		if prev != "" {
			backup, err := fileSum(context.Background(), filepath.Join(dir, "old", name))
			if err != nil {
				return err
			}
			if backup != prev {
				return fmt.Errorf("restore rollback copy of %s is invalid", name)
			}
		}
		pending = append(pending, name)
	}
	for _, name := range pending {
		dest := filepath.Join(home, name)
		if j.Before[name] == "" {
			err = os.Remove(dest)
		} else {
			err = os.Rename(filepath.Join(dir, "old", name), dest)
		}
		if err != nil {
			return err
		}
	}
	if err = syncDirectory(home); err != nil {
		return err
	}
	// Move the fence out of the startup path atomically, then clean up our
	// temporary copies. A crash during cleanup leaves a consistent home.
	retired, err := os.MkdirTemp(home, ".rolled-back-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(retired)
	if err = os.Rename(dir, filepath.Join(retired, "snapshot")); err != nil {
		return err
	}
	return syncDirectory(home)
}
