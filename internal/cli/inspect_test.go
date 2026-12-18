package cli

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

// A v1.1.1 task with a writer checkpoint but no review or test receipt.
// Do not depend on new fields when locating these older failed tasks.
func TestInspectTask(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	t.Setenv("USERPROFILE", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	c := &client{home: filepath.Join(base, "hub"), timeout: 5 * time.Second}
	if err := instance.Init(c.home, "127.0.0.1:7737"); err != nil {
		t.Fatal(err)
	}
	p := hub.Project{ID: uuid.NewString(), Name: "sample", Path: filepath.Join(base, "project dir"), Worktree: true}
	task := hub.Task{ID: uuid.NewString(), Input: hub.Input{ProjectID: p.ID, Prompt: "private prompt"},
		Status: hub.Failed, WorkerID: "local", Result: "private result", Reason: "review diff exceeds 96 KiB; split the task or review manually"}
	git := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v (%s)", args[0], err, data)
		}
	}
	git(base, "init", "--initial-branch=main", p.Path)
	git(p.Path, "config", "user.name", "Fixture")
	git(p.Path, "config", "user.email", "test@example.invalid")
	git(p.Path, "commit", "--allow-empty", "-m", "base")
	root := filepath.Join(c.home, "worker", "trees", instance.Digest(p.Path))
	wt, err := gitops.Prepare(t.Context(), p.Path, root, task.ID, "main")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(wt.Path, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("sample", "private diff text")
	write("another file", "abc")
	task.Branch = wt.Branch
	task.Commit, err = wt.Commit(t.Context(), "checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	// A status refresh can invoke both fsmonitor and clean filters. Inspect
	// only the immutable commits and registration, even when files changed.
	write("sample", "user edits")
	if runtime.GOOS != "windows" {
		git(p.Path, "config", "core.fsmonitor", "touch inspection-ran")
		git(p.Path, "config", "filter.audit.clean", "touch inspection-ran && cat")
		write(".gitattributes", "sample filter=audit\n")
	}
	listener, err := listenControl(c.home)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			t.Error("inspection must be read-only and authenticated")
		}
		enc := json.NewEncoder(w)
		switch r.URL.Path {
		case "/api/v1/tasks/" + task.ID:
			_ = enc.Encode(task)
		case "/api/v1/tasks/" + task.ID + "/evidence":
			_ = enc.Encode(map[string]string{"author": "writer"})
		case "/api/v1/projects/" + p.ID:
			_ = enc.Encode(p)
		default:
			t.Errorf("unexpected request %q", r.URL.Path)
			http.NotFound(w, r)
		}
	})}
	defer server.Close()
	go server.Serve(listener)
	report, err := c.inspectTask(t.Context(), task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != hub.Failed || !report.WriterCommitted || report.TestConfigured || report.TestMatchesCommit || report.ReviewMatchesCommit {
		t.Fatalf("incorrect evidence %#v", report)
	}
	tree := report.Worktree
	if tree == nil || tree.Head != task.Commit || tree.Base != wt.Base || tree.ChangedFiles != 2 {
		t.Fatalf("wrong worktree %#v", report)
	}
	if path, err := report.path(); err != nil || path != wt.Path {
		t.Fatalf("want %q, got %q (%v)", wt.Path, path, err)
	}
	data, err := json.Marshal(report)
	if err != nil || strings.Contains(string(data), "private") || strings.Contains(string(data), "user edits") {
		t.Fatal("inspection leaked request, response or file contents")
	}
	for _, dir := range []string{p.Path, wt.Path} {
		if _, err := os.Stat(filepath.Join(dir, "inspection-ran")); !os.IsNotExist(err) {
			t.Fatal("a project command ran")
		}
	}
	if data, err := os.ReadFile(filepath.Join(wt.Path, "sample")); err != nil || string(data) != "user edits" {
		t.Fatal("inspection changed uncommitted files")
	}
	t.Run("remote does not consult the local tree", func(t *testing.T) {
		remote := task
		remote.WorkerID = uuid.NewString()
		got := inspectSummary(t.Context(), c.home, remote, p, commitEvidence{})
		if got.Worktree != nil || !strings.Contains(got.WorktreeStatus, "Remote") {
			t.Fatalf("inspected a different worker's tree %#v", got)
		}
		if path, err := got.path(); err == nil || path != "" {
			t.Fatal("returned local path for remote task")
		}
	})
	t.Run("missing registration remains missing", func(t *testing.T) {
		other := task
		other.ID = uuid.NewString()
		other.Branch = "catdori/" + other.ID
		got := inspectSummary(t.Context(), c.home, other, p, commitEvidence{})
		if got.Worktree != nil {
			t.Fatal("returned an unrelated checkout")
		}
		if _, err := os.Stat(filepath.Join(root, "wt-"+other.ID)); !os.IsNotExist(err) {
			t.Fatal("created a missing checkout")
		}
	})
	if runtime.GOOS != "windows" {
		git(p.Path, "config", "--unset", "core.fsmonitor")
		git(p.Path, "config", "--unset", "filter.audit.clean")
	}
	git(wt.Path, "commit", "--allow-empty", "-m", "new HEAD")
	report, err = c.inspectTask(t.Context(), task.ID)
	if err != nil || report.Worktree == nil || report.Worktree.Head == task.Commit {
		t.Fatalf("did not report changed HEAD %#v %v", report, err)
	}
	if path, err := report.path(); err == nil || path != "" {
		t.Fatal("returned stale path")
	}
	git(wt.Path, "switch", "--detach")
	report, err = c.inspectTask(t.Context(), task.ID)
	if err != nil || report.Worktree != nil {
		t.Fatalf("accepted detached checkout %#v %v", report, err)
	}
}

func TestInspectCommitEvidence(t *testing.T) {
	sha := strings.Repeat("a", 40)
	task := hub.Task{ID: uuid.NewString(), Commit: sha}
	p := hub.Project{Test: []string{"make", "check"}}
	e := commitEvidence{
		Author: "writer", Reviewer: "reviewer", TestSHA: sha, ReviewSHA: sha,
		Test: &gitops.TestResult{SHA: sha, Passed: true, CommandSHA256: instance.Digest("make\x00check"), OutputSHA256: instance.Digest("ok")},
	}
	report := func() taskInspection { return inspectSummary(t.Context(), "", task, p, e) }
	if got := report(); !got.WriterCommitted || !got.TestConfigured || !got.TestMatchesCommit || !got.ReviewMatchesCommit {
		t.Fatalf("lost verified evidence %#v", got)
	}
	task.ReviewProgress = &hub.ReviewProgress{Parts: 2, Approved: 2}
	if got := report(); got.ReviewMatchesCommit || got.ReviewProgress == nil || got.ReviewProgress.Approved != 2 {
		t.Fatal("partial approvals do not include a final verdict")
	}
	task.ReviewProgress.Complete = true
	if !report().ReviewMatchesCommit {
		t.Fatal("missing complete review")
	}
	task.Commit = strings.Repeat("b", 40)
	if got := report(); got.TestMatchesCommit || got.ReviewMatchesCommit {
		t.Fatal("accepted evidence for another commit")
	}
	task.Commit = sha
	e.Reviewer = e.Author
	p.Test = []string{"make", "another"}
	if got := report(); got.TestMatchesCommit || got.ReviewMatchesCommit {
		t.Fatal("accepted writer self-review or previous test command")
	}
}

func TestInspectRejectsInvalidTaskID(t *testing.T) {
	c := &client{home: filepath.Join(t.TempDir(), "absent")}
	root := &cobra.Command{Use: "catdori", SilenceUsage: true, SilenceErrors: true}
	c.resources(root)
	root.SetArgs([]string{"task", "inspect", "../other", "--path"})
	if err := root.ExecuteContext(t.Context()); err == nil || !strings.Contains(err.Error(), "task ID") {
		t.Fatalf("expected invalid ID, got %v", err)
	}
}
