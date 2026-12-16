//go:build linux

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/spf13/cobra"
)

func runOfflineSetup(t *testing.T, c *client, args ...string) error {
	t.Helper()
	command := &cobra.Command{Use: "catdori", SilenceErrors: true, SilenceUsage: true}
	c.settings(command)
	command.SetArgs(append([]string{"setup", "--yes"}, args...))
	return command.ExecuteContext(t.Context())
}

func TestSystemdSetupRestoresConfig(t *testing.T) {
	f := serviceTestDir(t)
	t.Chdir(f.root)
	path := filepath.Join(f.s.home, "config.json")
	original := f.read(path)
	t.Setenv("TEST_FAIL", "start "+timerUnit)
	args := []string{"--listen", "127.0.0.1:8220", "--omp", "./tools/omp", "--superkit", "./extensions/kit", "--auto-update"}
	if err := runOfflineSetup(t, f.c, args...); err == nil {
		t.Fatal("failure ignored")
	}
	if !bytes.Equal(original, f.read(path)) || f.c.managed() {
		t.Fatal("configuration changed after failed service registration")
	}
	requireService(t, runOfflineSetup(t, f.c, args...))
	cfg, err := instance.Load(f.s.home)
	requireService(t, err)
	if cfg.OMP != filepath.Join(f.root, "tools", "omp") || cfg.SuperkitPath != filepath.Join(f.root, "extensions", "kit") || cfg.Listen != "127.0.0.1:8220" {
		t.Fatal("relative tool paths or listen setting were not preserved")
	}
	if !f.c.managed() {
		t.Fatal("auto-update did not register systemd")
	}
	f.state(timerUnit+".active", true)
}

func TestSetupWithoutService(t *testing.T) {
	f := serviceTestDir(t)
	requireService(t, runOfflineSetup(t, f.c, "--omp", "unavailable-omp"))
	f.absent(filepath.Join(f.root, "actions"))
	if f.c.managed() {
		t.Fatal("registration was not requested")
	}
	requireService(t, os.Remove(filepath.Join(f.bin, "systemctl")))
	if err := runOfflineSetup(t, f.c, "--systemd"); err == nil {
		t.Fatal("missing user manager ignored")
	}
	f.absent(filepath.Join(f.s.dir, hubUnit))
	requireService(t, f.c.uninstallAt(t.Context(), f.s.exe))
	f.absent(f.s.exe)
	f.read(filepath.Join(f.s.home, "config.json"))
}
