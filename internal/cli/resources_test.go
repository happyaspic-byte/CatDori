package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/spf13/cobra"
)

func TestRemoteOnlyRejectsNonRelativeProjectPathsBeforeContactingHub(t *testing.T) {
	c := &client{home: filepath.Join(t.TempDir(), "no-hub")}
	for _, dir := range []string{
		"/srv/app", "//host/share", `C:\projects\app`, "C:/projects/app", "C:app",
		`\\host\share`, `team\app`, ".", "..", "../app", "team/../app", "team/./app", "team//app", "",
	} {
		root := &cobra.Command{Use: "catdori", SilenceUsage: true, SilenceErrors: true}
		c.resources(root)
		root.SetArgs([]string{"project", "add", "demo", dir, "--remote-only"})
		if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "--remote-only") {
			t.Errorf("expected a --remote-only validation error for %q, got %v", dir, err)
		}
	}
}

func TestTaskListRejectsUnknownArchivedFilter(t *testing.T) {
	c := &client{home: filepath.Join(t.TempDir(), "no-hub")}
	root := &cobra.Command{Use: "catdori", SilenceUsage: true, SilenceErrors: true}
	c.resources(root)
	root.SetArgs([]string{"task", "list", "--archived", "recent"})
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "--archived all or --archived only") {
		t.Errorf("expected an archived filter error, got %v", err)
	}
}

func TestProjectUpdateValidatesFlagsBeforeContactingHub(t *testing.T) {
	home := filepath.Join(t.TempDir(), "no-hub")
	if err := instance.Init(home, "127.0.0.1:7737"); err != nil {
		t.Fatal(err)
	}
	c := &client{home: home}
	run := func(args ...string) error {
		root := &cobra.Command{Use: "catdori", SilenceUsage: true, SilenceErrors: true}
		c.resources(root)
		root.SetArgs(args)
		return root.ExecuteContext(t.Context())
	}
	if err := run("project", "update", "p1"); err == nil || !strings.Contains(err.Error(), "at least one project field") {
		t.Errorf("expected empty update error, got %v", err)
	}
	if err := run("project", "update", "p1", "--path", "/srv/app", "--remote-only"); err == nil || !strings.Contains(err.Error(), "--remote-only") {
		t.Errorf("expected --remote-only path error, got %v", err)
	}
	// A valid auto-merge toggle clears local validation and reaches the hub lookup.
	if err := run("project", "update", "p1", "--auto-merge=false"); err == nil || !strings.Contains(err.Error(), "local hub endpoint unavailable") {
		t.Errorf("unexpected error for --auto-merge=false: %v", err)
	}
}

func TestWatchCommandsValidateBeforeContactingHub(t *testing.T) {
	home := filepath.Join(t.TempDir(), "no-hub")
	if err := instance.Init(home, "127.0.0.1:7737"); err != nil {
		t.Fatal(err)
	}
	c := &client{home: home}
	run := func(args ...string) error {
		root := &cobra.Command{Use: "catdori", SilenceUsage: true, SilenceErrors: true}
		c.resources(root)
		root.SetArgs(args)
		return root.ExecuteContext(t.Context())
	}
	if err := run("watch", "update", "w1"); err == nil || !strings.Contains(err.Error(), "at least one watch field") {
		t.Errorf("expected empty watch update error, got %v", err)
	}
	if err := run("watch", "add", "owner/repo", "--project", "p1", "--mode", "observe"); err == nil || !strings.Contains(err.Error(), "local hub endpoint unavailable") {
		t.Errorf("unexpected watch add error: %v", err)
	}
	if err := run("watch", "list"); err == nil || !strings.Contains(err.Error(), "local hub endpoint unavailable") {
		t.Errorf("unexpected watch list error: %v", err)
	}
}
