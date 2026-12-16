package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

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
	if action == "rollback" {
		staged, err = maintenance.PrepareRollback(ctx, exe)
	} else {
		staged, err = maintenance.PrepareUpdate(ctx, exe, release, file, hash)
	}
	if err != nil {
		return err
	}
	defer staged.Close()
	result := map[string]any{"action": action, "changed": staged.Changed(), "executable": exe}
	if !staged.Changed() {
		result["version"] = instance.Version
		return c.emit(result)
	}
	var stopped bool
	if restart {
		// Skip an avoidable outage when the hub still owns work. The
		// locked check below catches admissions racing this first read.
		if err = maintenance.CheckIdle(ctx, c.home); err != nil {
			return err
		}
		if stopped, err = c.stopHub(ctx); err != nil {
			return err
		}
	}
	apply := func(ctx context.Context, candidate *maintenance.PreparedUpdate) error {
		lock, e := instance.Lock(c.home)
		if e != nil {
			return e
		}
		defer lock.Unlock()
		if e = maintenance.CheckIdle(ctx, c.home); e != nil {
			return e
		}
		return candidate.Apply(ctx)
	}
	err = apply(ctx, staged)
	if restart && (err == nil || stopped) {
		after, statErr := os.Stat(exe)
		startCtx, startCancel := context.WithTimeout(context.Background(), c.timeout)
		defer startCancel()
		health, startErr := c.startHealth(startCtx)
		if startErr != nil && err == nil && action == "update" && statErr == nil && !os.SameFile(before, after) {
			stopCtx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if stopErr := c.stop(stopCtx); stopErr != nil {
				return errors.Join(startErr, stopErr)
			}
			if closeErr := staged.Close(); closeErr != nil {
				return errors.Join(startErr, closeErr)
			}
			rollback, rbErr := maintenance.PrepareRollback(stopCtx, exe)
			if rbErr != nil {
				return errors.Join(startErr, rbErr)
			}
			defer rollback.Close()
			if rbErr := apply(stopCtx, rollback); rbErr != nil {
				return errors.Join(startErr, rbErr)
			}
			_, recoverErr := c.startHealth(stopCtx)
			return errors.Join(fmt.Errorf("update rolled back after startup failure: %w", startErr), recoverErr)
		}
		if err = errors.Join(err, startErr); err == nil {
			err = json.Unmarshal(health, &result)
		}
	}
	if err = errors.Join(err, staged.Close()); err != nil {
		return err
	}
	return c.emit(result)
}
