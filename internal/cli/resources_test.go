package cli

import (
	"path/filepath"
	"strings"
	"testing"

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
