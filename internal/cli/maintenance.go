package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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
		return maintenance.Update(ctx, exe, release, file, hash)
	}
	err = apply(ctx)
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
func (c *client) uninstall(ctx context.Context) error {
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	marker := exe + ".installed"
	data, e := instance.ReadPrivate(marker)
	if e != nil || strings.TrimSpace(string(data)) != "catdori-install-v1" {
		return errors.New("not managed by install.sh; remove the binary via the original installation method")
	}
	if e := c.stop(ctx); e != nil {
		return e
	}
	l, e := instance.Lock(c.home)
	if e != nil {
		return e
	}
	defer l.Unlock()
	if e = c.idle(ctx); e != nil {
		return e
	}
	if c.managed() {
		dir, err := unitDir()
		if err != nil {
			return err
		}
		for _, unit := range []string{"catdori-update.timer", "catdori-update.service", "catdori.service"} {
			path := filepath.Join(dir, unit)
			b, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil || !strings.HasPrefix(string(b), unitMarker(c.home)) {
				return fmt.Errorf("refusing to remove unmanaged %s", path)
			}
			if unit != "catdori-update.service" {
				if err := systemctl(ctx, "disable", "--now", unit); err != nil {
					return err
				}
			}
			if err := os.Remove(path); err != nil {
				return err
			}
		}
		if err := systemctl(ctx, "daemon-reload"); err != nil {
			return err
		}
		if err := os.Remove(filepath.Join(c.home, "systemd-user")); err != nil {
			return err
		}
	}
	if e = os.Remove(exe); e != nil {
		return e
	}
	if e = os.Remove(marker); e != nil {
		return e
	}
	return c.emit(map[string]string{"removed": exe, "retained": c.home})
}
func unitDir() (string, error) {
	home, err := os.UserConfigDir()
	return filepath.Join(home, "systemd", "user"), err
}
func systemctl(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "systemctl", append([]string{"--user"}, args...)...)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
func unitMarker(home string) string { return "# Managed by CatDori " + instance.Digest(home) + "\n" }
func quoteUnit(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s) + `"`
}
func (c *client) register(ctx context.Context, updates bool) error {
	if runtime.GOOS != "linux" {
		return errors.New("systemd registration requires Linux")
	}
	exe, e := os.Executable()
	if e != nil {
		return e
	}
	dir, e := unitDir()
	if e != nil {
		return e
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if strings.ContainsAny(exe+c.home+os.Getenv("PATH"), "\r\n") {
		return errors.New("invalid unit path")
	}
	env := "Environment=" + quoteUnit("PATH="+os.Getenv("PATH")) + "\n"
	bin := quoteUnit(exe) + " --home " + quoteUnit(c.home)
	units := map[string]string{"catdori.service": `[Unit]
Description=CatDori OMP orchestration hub
After=network-online.target

[Service]
Type=simple
` + env + "ExecStart=" + bin + ` serve
Restart=on-failure
RestartSec=5s
KillMode=process
TimeoutStopSec=45s
UMask=0077
NoNewPrivileges=yes

[Install]
WantedBy=default.target
`}
	if updates {
		units["catdori-update.service"] = `[Unit]
Description=Install a verified CatDori release

[Service]
Type=oneshot
UMask=0077
` + env + "ExecStart=" + bin + " update --restart\n"
		units["catdori-update.timer"] = `[Unit]
Description=Check CatDori releases weekly

[Timer]
OnCalendar=weekly
RandomizedDelaySec=2h
Persistent=true

[Install]
WantedBy=timers.target
`
	}
	for name, unit := range units {
		path := filepath.Join(dir, name)
		old, err := os.ReadFile(path)
		if !os.IsNotExist(err) && (err != nil || !strings.HasPrefix(string(old), unitMarker(c.home))) {
			return fmt.Errorf("unmanaged unit exists: %s", path)
		}
		if err := instance.WriteFile(path, []byte(unitMarker(c.home)+unit)); err != nil {
			return err
		}
	}
	if err := systemctl(ctx, "daemon-reload"); err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", "catdori.service"); err != nil {
		return err
	}
	if err := instance.WriteFile(filepath.Join(c.home, "systemd-user"), []byte("catdori.service\n")); err != nil {
		return err
	}
	if updates {
		return systemctl(ctx, "enable", "--now", "catdori-update.timer")
	}
	return nil
}
