//go:build linux || darwin

package cli

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUninstallBeforeInit(t *testing.T) {
	for _, scenario := range []string{"missing home", "empty home", "partial home", "missing marker", "invalid marker", "linked home"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("HOME", dir)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, ".config"))
			c := &client{home: filepath.Join(dir, ".catdori")}
			exe := filepath.Join(dir, "catdori")
			marker := exe + ".installed"
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			check(os.WriteFile(exe, []byte("installed executable"), 0700))
			if scenario != "missing marker" {
				check(os.WriteFile(marker, []byte("catdori-install-v1\n"), 0600))
			}
			switch scenario {
			case "empty home", "partial home":
				check(os.Mkdir(c.home, 0700))
				if scenario == "partial home" {
					check(os.WriteFile(filepath.Join(c.home, "hub.db"), []byte("keep"), 0600))
				}
			case "invalid marker":
				check(os.WriteFile(marker, []byte("other installer"), 0600))
			case "linked home":
				check(os.Symlink(dir, c.home))
			}
			err := c.uninstallAt(t.Context(), exe)
			if scenario != "missing home" && scenario != "empty home" {
				if err == nil {
					t.Fatal("removed an unverified installation")
				}
				_, err = os.Stat(exe)
				check(err)
				return
			}
			check(err)
			for _, name := range []string{exe, marker} {
				if _, err := os.Lstat(name); !os.IsNotExist(err) {
					t.Errorf("installation file remains: %s", name)
				}
			}
			if scenario == "missing home" {
				if _, err := os.Lstat(c.home); !os.IsNotExist(err) {
					t.Fatal("uninstall created a data directory")
				}
			} else if entries, err := os.ReadDir(c.home); err != nil || len(entries) != 0 {
				t.Fatal("uninstall changed the empty data directory")
			}
		})
	}
}
