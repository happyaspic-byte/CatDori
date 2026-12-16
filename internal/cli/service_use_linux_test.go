package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/maintenance"
)

func TestUninstallRestoresServiceWhenAnotherHubUsesBinary(t *testing.T) {
	f := serviceTestDir(t)
	requireService(t, f.s.register(t.Context(), true))
	requireService(t, os.WriteFile(filepath.Join(f.root, hubUnit+".active"), nil, 0600))
	use, err := maintenance.LockHub(f.s.exe)
	requireService(t, err)
	if use == nil {
		t.Fatal("expected a shared installation lock")
	}
	defer use.Unlock()

	if err := f.c.uninstallAt(t.Context(), f.s.exe); err == nil || !strings.Contains(err.Error(), "another hub") {
		t.Fatalf("expected installation in use: %v", err)
	}
	f.read(f.s.exe)
	f.read(f.s.exe + ".installed")
	f.state(hubUnit+".active", true)
	f.assertInstalled()
}
