package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/maintenance"
)

func (c *client) maintenance(root *cobra.Command) {
	var activate, yes bool
	backup := cmd("backup ARCHIVE", "Create a verified private archive of hub state", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		if e := maintenance.Backup(cmd.Context(), c.home, args[0]); e != nil {
			return e
		}
		return c.emit(map[string]string{"backup": args[0]})
	})
	restore := cmd("restore [ARCHIVE]", "Restore an offline hub or acknowledge restore review", cobra.MaximumNArgs(1), func(cmd *cobra.Command, args []string) error {
		if !yes {
			return errors.New("use --yes after reviewing the backup and confirming the hub is stopped")
		}
		if activate && len(args) == 0 {
			if e := maintenance.Unfreeze(cmd.Context(), c.home); e != nil {
				return e
			}
			return c.emit(map[string]bool{"activated": true})
		}
		if activate || len(args) != 1 {
			return errors.New("provide an archive OR --activate")
		}
		if e := maintenance.Restore(cmd.Context(), c.home, args[0]); e != nil {
			return e
		}
		return c.emit(map[string]any{"restored": args[0], "automation": "paused", "next": "review restored jobs, then stop the hub and run catdori restore --activate --yes"})
	})
	restore.Flags().BoolVar(&activate, "activate", false, "resume restored automation on the next start")
	restore.Flags().BoolVar(&yes, "yes", false, "confirm replacement or activation")
	root.AddCommand(backup, restore)
	for _, action := range []string{"update", "rollback"} {
		var release, file, checksum string
		var restart bool
		m := cmd(action, "Install a verified release or restore the previous binary", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
			return c.changeBinary(cmd.Context(), action, release, file, checksum, restart)
		})
		if action == "update" {
			m.Flags().StringVar(&release, "release", "latest", "GitHub release tag (vX.Y.Z) or latest")
			m.Flags().StringVar(&file, "file", "", "local CatDori binary for offline update")
			m.Flags().StringVar(&checksum, "sha256", "", "trusted SHA256 (required for --file)")
		}
		m.Flags().BoolVar(&restart, "restart", false, "stop before changing binaries and verify service startup afterwards")
		root.AddCommand(m)
	}
	var confirm bool
	uninstall := cmd("uninstall", "Remove this user's service and installed binary, keeping all data", cobra.NoArgs, func(cmd *cobra.Command, _ []string) error {
		if !confirm {
			return errors.New("use --yes to remove the installed binary and user service")
		}
		return c.uninstall(cmd.Context())
	})
	uninstall.Flags().BoolVar(&confirm, "yes", false, "confirm uninstall")
	root.AddCommand(uninstall)
}

func (c *client) idle(ctx context.Context) error {
	if _, e := os.Stat(filepath.Join(c.home, hub.Database)); os.IsNotExist(e) {
		return nil
	}
	db, err := hub.OpenDB(ctx, c.home)
	if err != nil {
		return err
	}
	defer db.Close()
	var active bool
	if err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM records WHERE kind='active')").Scan(&active); err != nil {
		return err
	}
	if active {
		return errors.New("active worker attempts; start the hub to reconcile them before maintenance")
	}
	return nil
}
func (c *client) changeBinary(ctx context.Context, action, release, file, hash string, restart bool) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	before, err := os.Stat(exe)
	if err != nil {
		return err
	}
	var staged *maintenance.PreparedUpdate
	if action == "update" {
		staged, err = maintenance.PrepareUpdate(ctx, exe, release, file, hash)
		if err != nil {
			return err
		}
		defer staged.Close()
		if !staged.Changed() {
			return c.emit(map[string]any{"action": action, "changed": false, "executable": exe, "version": instance.Version})
		}
	}
	if restart {
		if err = c.stop(ctx); err != nil {
			return err
		}
	}
	apply := func(ctx context.Context) error {
		lock, e := instance.Lock(c.home)
		if e != nil {
			return e
		}
		defer lock.Unlock()
		if e = c.idle(ctx); e != nil {
			return e
		}
		if action == "rollback" {
			return maintenance.Rollback(exe)
		}
		return staged.Apply(ctx)
	}
	err = apply(ctx)
	if staged != nil {
		err = errors.Join(err, staged.Close())
	}
	if restart {
		after, statErr := os.Stat(exe)
		startCtx, startCancel := context.WithTimeout(context.Background(), c.timeout)
		defer startCancel()
		startErr := c.start(startCtx)
		if startErr != nil && err == nil && action == "update" && statErr == nil && !os.SameFile(before, after) {
			stopCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if stopErr := c.stop(stopCtx); stopErr != nil {
				return errors.Join(startErr, stopErr)
			}
			action = "rollback"
			if rbErr := apply(stopCtx); rbErr != nil {
				return errors.Join(startErr, rbErr)
			}
			return errors.Join(fmt.Errorf("update rolled back after startup failure: %w", startErr), c.start(stopCtx))
		}
		return errors.Join(err, startErr)
	}
	if err != nil {
		return err
	}
	return c.emit(map[string]string{"action": action, "executable": exe})
}
