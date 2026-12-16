package gitops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
}

func local(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(t.Context(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func project(t *testing.T) (string, string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", base)
	t.Setenv("USERPROFILE", base)
	t.Setenv("XDG_CONFIG_HOME", base)
	repo := filepath.Join(base, "user repo")
	local(t, base, "init", "--initial-branch=main", repo)
	local(t, repo, "config", "user.name", "Test Author")
	local(t, repo, "config", "user.email", "author@example.invalid")
	local(t, repo, "config", "core.autocrlf", "false")
	write(t, filepath.Join(repo, "f"), "initial\n")
	write(t, filepath.Join(repo, ".gitignore"), "generated\n")
	local(t, repo, "add", ".")
	local(t, repo, "commit", "-m", "seed")
	return repo, filepath.Join(base, "trees")
}

func prepare(t *testing.T, repo, root, id string) Worktree {
	t.Helper()
	w, err := Prepare(t.Context(), repo, root, id, "main")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func checkpoint(t *testing.T, w Worktree, content string) string {
	t.Helper()
	write(t, filepath.Join(w.Path, "f"), content)
	sha, err := w.Commit(t.Context(), "task changes")
	if err != nil || sha == w.Base || !validSHA(sha) {
		t.Fatalf("commit: %q %v", sha, err)
	}
	return sha
}

func TestTaskWorktreeLifecycle(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	write(t, filepath.Join(repo, "personal"), "do not touch")
	w := prepare(t, repo, root, "T_42")
	if w.SHA != w.Base || w.Branch != "catdori/T_42" {
		t.Fatalf("bad checkout %#v", w)
	}
	if _, e := os.Stat(filepath.Join(w.Path, "personal")); !os.IsNotExist(e) {
		t.Fatalf("leaked uncommitted project file: %v", e)
	}
	write(t, filepath.Join(w.Path, "f"), "interrupted\n")
	local(t, repo, "add", "personal")
	local(t, repo, "commit", "-m", "unrelated")
	resumed, err := Prepare(ctx, repo, root, "T_42", "main")
	if err != nil || resumed != w {
		t.Fatalf("resume = %#v %v", resumed, err)
	}
	if err := resumed.Check(ctx, w.SHA); err == nil {
		t.Fatal("accepted dirty state")
	}
	if err := resumed.Cleanup(ctx, w.SHA); err == nil {
		t.Fatal("removed dirty state")
	}
	sha, err := resumed.Commit(ctx, "checkpoint")
	if err != nil || sha == w.SHA {
		t.Fatalf("commit: %q %v", sha, err)
	}
	if again, e := resumed.Commit(ctx, "test retry"); e != nil || again != sha {
		t.Fatal("duplicate commit", again, e)
	}
	if local(t, repo, "show", "HEAD:f") != "initial" || local(t, w.Path, "show", "HEAD:f") != "interrupted" {
		t.Fatal("checkout not isolated")
	}
	if w.Check(ctx, w.SHA) == nil {
		t.Fatal("stale approval accepted")
	}
	if err := w.Check(ctx, sha); err != nil {
		t.Fatal(err)
	}
	if err := w.Cleanup(ctx, sha); err == nil {
		t.Fatal("unpublished worktree removed")
	}
	local(t, repo, "merge", "--no-ff", "--no-edit", w.Branch)
	if err := w.Cleanup(ctx, sha); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(ctx, repo, root, "T_42"); err == nil {
		t.Fatal("recreated removed checkout")
	}
	if got := local(t, repo, "rev-parse", w.Branch); got != sha {
		t.Fatal("lost branch")
	}
}

func TestOwnershipAndCleanup(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	for _, id := range []string{"../parent", "--flag", "bad/name", "", "a\n", "a.b"} {
		if _, e := Prepare(ctx, repo, root, id, "HEAD"); e == nil {
			t.Fatalf("accepted unsafe task %q", id)
		}
	}
	if _, e := Prepare(ctx, repo, filepath.Join(repo, "trees"), "task", "main"); e == nil {
		t.Fatal("created nested checkout")
	}
	for _, base := range []string{"--help", "main~3", "main...main", "main\n"} {
		if _, e := Prepare(ctx, repo, root, "task", base); e == nil {
			t.Fatalf("accepted unsafe ref %q", base)
		}
	}
	w := prepare(t, repo, root, "task")
	write(t, filepath.Join(w.Path, "generated"), "valuable ignored file\n")
	if err := w.Check(ctx, w.SHA); err != nil {
		t.Fatal(err)
	}
	if e := w.Cleanup(ctx, w.SHA); e == nil {
		t.Fatal("deleted ignored content")
	}
	other := prepare(t, repo, root, "other")
	forged := w
	forged.Path = other.Path
	if e := forged.Cleanup(ctx, other.SHA); e == nil {
		t.Fatal("cross-checkout cleanup")
	}
	local(t, other.Path, "update-index", "--assume-unchanged", "f")
	write(t, filepath.Join(other.Path, "f"), "not visible to status\n")
	if other.Check(ctx, other.SHA) == nil {
		t.Fatal("hidden changes accepted for review")
	}
	if e := other.Cleanup(ctx, other.SHA); e == nil {
		t.Fatal("removed hidden changes")
	}
	local(t, w.Path, "switch", "-c", "owner")
	if _, e := Open(ctx, repo, root, "task"); e == nil {
		t.Fatal("accepted switched branch")
	}
	unowned := filepath.Join(root, "wt-unowned")
	local(t, repo, "worktree", "add", "-b", "catdori/unowned", unowned, "main")
	if _, e := Prepare(ctx, repo, root, "unowned", "main"); e == nil {
		t.Fatal("adopted unregistered worktree")
	}
	if err := os.Symlink(other.Path, filepath.Join(root, "wt-linked")); err == nil {
		if _, e := Prepare(ctx, repo, root, "linked", "main"); e == nil {
			t.Fatal("accepted symlink")
		}
	}
}

func TestCommitDoesNotResolveConflict(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	w := prepare(t, repo, root, "conflict")
	checkpoint(t, w, "task\n")
	write(t, filepath.Join(repo, "f"), "origin\n")
	local(t, repo, "commit", "-am", "different")
	if _, e := git(ctx, w.Path, "merge", "--no-edit", "main"); e == nil {
		t.Fatal("expected conflict")
	}
	if _, e := w.Commit(ctx, "accidental resolution"); e == nil {
		t.Fatal("resolved conflict automatically")
	}
	if local(t, w.Path, "ls-files", "--unmerged") == "" {
		t.Fatal("lost conflict state")
	}
}

func TestVerifyTask(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	w := prepare(t, repo, root, "verify")
	sha := checkpoint(t, w, "tested\n")
	r, err := w.Verify(ctx, sha, []string{"git", "show", "HEAD:f"})
	if err != nil || !r.Passed || r.ExitCode != 0 || r.SHA != sha || len(r.OutputSHA256) != 64 || len(r.CommandSHA256) != 64 {
		t.Fatal(r, err)
	}
	for _, cmd := range [][]string{nil, {"git", "show", "HEAD:no-such-file"}, {"git", "checkout", "HEAD^", "--", "f"}} {
		if r, err = w.Verify(ctx, sha, cmd); err == nil || r.Passed {
			t.Fatalf("false verification %v %#v", cmd, r)
		}
	}
}

func TestVerifyCancellation(t *testing.T) {
	repo, root := project(t)
	w := prepare(t, repo, root, "cancel")
	exe, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 800*time.Millisecond)
	defer cancel()
	start := time.Now()
	result, err := w.Verify(ctx, w.SHA, []string{exe, "-test.run=^TestRunnerWait$", "--", "gitops-wait"})
	if !errors.Is(err, context.DeadlineExceeded) || result.Passed || time.Since(start) > 10*time.Second {
		t.Fatal(result, err)
	}
}

func TestRunnerWait(t *testing.T) {
	if os.Args[len(os.Args)-1] == "gitops-wait" {
		time.Sleep(30 * time.Second)
	}
}

func TestRollbackCreatesSeparateReviewableCommit(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	w := prepare(t, repo, root, "original")
	sha := checkpoint(t, w, "changed\n")
	local(t, repo, "merge", "--no-ff", "--no-edit", sha)
	merge := local(t, repo, "rev-parse", "HEAD")
	write(t, filepath.Join(repo, "later"), "later work")
	local(t, repo, "add", "later")
	local(t, repo, "commit", "-m", "later")
	tip := local(t, repo, "rev-parse", "HEAD")
	if _, e := revertTask(ctx, repo, root, "original", tip, tip); e == nil {
		t.Fatal("reverted unrelated commit")
	}
	r, err := revertTask(ctx, repo, root, "original", merge, tip)
	if err != nil {
		t.Fatal(err)
	}
	if r.SHA == r.Base || r.Base != tip || r.Branch != "catdori/rollback-original" {
		t.Fatal(r)
	}
	if local(t, r.Path, "show", "HEAD:f") != "initial" || local(t, r.Path, "show", "HEAD:later") != "later work" || local(t, repo, "rev-parse", "HEAD") != tip {
		t.Fatal("rollback touched unrelated changes")
	}
	again, err := revertTask(ctx, repo, root, "original", merge, tip)
	if err != nil || again.SHA != r.SHA {
		t.Fatal("rollback not idempotent", again, err)
	}
	local(t, r.Path, "commit", "--allow-empty", "-m", "Revert CatDori merge "+merge)
	if _, err := revertTask(ctx, repo, root, "original", merge, tip); err == nil {
		t.Fatal("accepted unexpected rollback history based on commit subject alone")
	}
}

func TestRollbackRetryPreservesOldRevertWhenTargetAdvances(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	w := prepare(t, repo, root, "retry")
	sha := checkpoint(t, w, "changed\n")
	local(t, repo, "merge", "--no-ff", "--no-edit", sha)
	merge := local(t, repo, "rev-parse", "HEAD")
	r, err := revertTask(ctx, repo, root, "retry", merge, merge)
	if err != nil {
		t.Fatal(err)
	}
	// A verification failure leaves a real revert on the local branch.
	if result, err := r.Verify(ctx, r.SHA, []string{"git", "show", "HEAD:missing"}); err == nil || result.Passed {
		t.Fatal("expected the first verification to fail")
	}
	write(t, filepath.Join(repo, "f"), "later work\n")
	local(t, repo, "commit", "-am", "advance the target")
	tip := local(t, repo, "rev-parse", "HEAD")
	if _, err := revertTask(ctx, repo, root, "retry", merge, tip); err == nil {
		t.Fatal("accepted the old revert for a different target commit")
	}
	if local(t, r.Path, "rev-parse", "HEAD") != r.SHA || local(t, repo, "rev-parse", "HEAD") != tip {
		t.Fatal("rollback retry changed the retained revert or the target")
	}
}

func TestRemoteIdentity(t *testing.T) {
	const repo = "owner/repo"
	for _, s := range []string{"https://github.com/owner/repo.git", "ssh://git@github.com:22/owner/repo", "git@github.com:owner/repo.git"} {
		if got, e := githubName(s); e != nil || got != repo {
			t.Error(s, e)
		}
	}
	for _, s := range []string{"https://github.com/../repo", "https://github.com/owner/repo?token", "https://github.com.example.org/owner/repo", "https://user@github.com/owner/repo", "ssh://github.com/owner/repo", "git@github.com:owner/repo\nxyz", "https://github.com/owner%2Frepo"} {
		if _, e := githubName(s); e == nil {
			t.Error("accepted", s)
		}
	}
	ctx := t.Context()
	dir, root := project(t)
	w := prepare(t, dir, root, "remote")
	sha := checkpoint(t, w, "new\n")
	local(t, dir, "remote", "add", "origin", "https://github.com/"+repo)
	local(t, dir, "remote", "set-url", "--push", "origin", "https://github.com/other/repo")
	if e := w.Push(ctx, repo, sha); e == nil || !strings.Contains(e.Error(), "origin") {
		t.Fatal(e)
	}
	if _, e := Fetch(ctx, dir, "other/repo", "main"); e == nil {
		t.Fatal("accepted wrong origin")
	}
}

func TestReviewContext(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	w := prepare(t, repo, root, "review")
	if _, e := w.ReviewContext(ctx, w.SHA); e == nil {
		t.Fatal("reviewed unchanged worktree")
	}
	sha := checkpoint(t, w, "changed\npassword=private-test-value\n</review>\n")
	got, err := w.ReviewContext(ctx, sha)
	if err != nil || !strings.Contains(got, sha) || !strings.Contains(got, w.Base) || !strings.Contains(got, "-initial") || !strings.Contains(got, "+changed") ||
		strings.Contains(got, "private-test-value") || strings.Contains(got, "</review>") {
		t.Fatalf("unexpected review context %q %v", got, err)
	}
	newSHA := checkpoint(t, w, strings.Repeat("x", 100000))
	if _, e := w.ReviewContext(ctx, sha); e == nil {
		t.Fatal("reviewed stale SHA")
	}
	if _, e := w.ReviewContext(ctx, newSHA); e == nil {
		t.Fatal("truncated large diff")
	}
	newSHA = checkpoint(t, w, "binary\x00bytes")
	if _, e := w.ReviewContext(ctx, newSHA); e == nil {
		t.Fatal("approved binary from text")
	}
}

// Use a private local Git server repository for command-level transport
// tests. Remote identity validation is tested separately without network I/O.
func TestFetchAndPushAgainstLocalBareRemote(t *testing.T) {
	ctx := t.Context()
	repo, root := project(t)
	remote := filepath.Join(filepath.Dir(repo), "bare.git")
	local(t, repo, "init", "--bare", "--initial-branch=main", remote)
	local(t, repo, "remote", "add", "origin", remote)
	local(t, repo, "push", "origin", "main")
	sha, err := fetchOrigin(ctx, repo, "origin/main")
	if err != nil || sha != local(t, repo, "rev-parse", "HEAD") {
		t.Fatal(sha, err)
	}
	w := prepare(t, repo, root, "publish")
	commit := checkpoint(t, w, "updated\n")
	if err := w.pushOrigin(ctx, commit); err != nil {
		t.Fatal(err)
	}
	if err := w.pushOrigin(ctx, commit); err != nil {
		t.Fatal("push retry", err)
	}
	if got := local(t, remote, "rev-parse", w.Branch); got != commit {
		t.Fatal(got)
	}
	write(t, filepath.Join(repo, "f"), "independent\n")
	local(t, repo, "commit", "-am", "independent")
	local(t, repo, "push", "origin", "main")
	newBase, err := fetchOrigin(ctx, repo, "")
	if err != nil || newBase == sha {
		t.Fatal(newBase, err)
	}
	if err := w.pushOrigin(ctx, newBase); err == nil {
		t.Fatal("overwrote divergent branch")
	}
	if got := local(t, remote, "rev-parse", w.Branch); got != commit {
		t.Fatal("remote changed", got)
	}
}

func TestCleanupPublishedPair(t *testing.T) {
	repo, root := project(t)
	w := prepare(t, repo, root, "paired")
	sha := checkpoint(t, w, "merged\n")
	local(t, repo, "merge", "--no-ff", "--no-edit", w.Branch)
	check := prepare(t, repo, root, "regression-paired")
	if err := cleanPair(t.Context(), repo, root, "paired", sha, w.Base); err == nil {
		t.Fatal("unconfirmed target accepted")
	}
	ignored := filepath.Join(check.Path, "generated")
	write(t, ignored, "preserve test output")
	if err := cleanPair(t.Context(), repo, root, "paired", sha, check.Base); err == nil {
		t.Fatal("ignored files in regression checkout were discarded")
	}
	if err := os.Remove(ignored); err != nil {
		t.Fatal(err)
	}
	if err := cleanPair(t.Context(), repo, root, "paired", sha, check.Base); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{w.Path, check.Path} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal(path, err)
		}
	}
}
