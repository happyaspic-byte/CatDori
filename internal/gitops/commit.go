package gitops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Refuse conflicted and in-progress operations before staging. In particular,
// "git add -A" must never silently resolve an agent's unfinished merge.
func (w Worktree) conflicts(ctx context.Context) error {
	dir, err := git(ctx, w.Path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "BISECT_LOG", "sequencer", "rebase-apply", "rebase-merge"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return fmt.Errorf("Git operation in progress (%s), checkout retained", name)
		}
	}
	paths, err := git(ctx, w.Path, "ls-files", "--unmerged", "-z")
	if err != nil {
		return err
	}
	if paths != "" {
		return errors.New("unresolved Git conflicts, checkout retained")
	}
	return nil
}

func (w Worktree) clean(ctx context.Context, includeIgnored bool) error {
	args := []string{"status", "--porcelain=v1", "-z", "--ignore-submodules=none", "--untracked-files=normal"}
	if includeIgnored {
		args = append(args, "--ignored=matching")
	}
	status, err := git(ctx, w.Path, args...)
	if err != nil {
		return err
	}
	if status != "" {
		return errors.New("worktree has uncommitted files")
	}
	return nil
}

// Check invalidates previous evidence as soon as the branch or worktree
// changes. Verify, independent review, push and cleanup share this guard.
func (w Worktree) Check(ctx context.Context, sha string) error {
	if !validSHA(sha) {
		return errors.New("a full commit SHA is required")
	}
	current, err := w.reopen(ctx)
	if err != nil {
		return err
	}
	if sha != current.SHA {
		return errors.New("task HEAD changed, review and tests must be repeated")
	}
	if err := w.conflicts(ctx); err != nil {
		return err
	}
	if err := w.clean(ctx, false); err != nil {
		return err
	}
	if err := visibleIndex(ctx, w.Path); err != nil {
		return err
	}
	// Status and the complete index scan can take time in a large project.
	// Reject evidence if a concurrent checkout or commit changed their basis.
	branch, err := git(ctx, w.Path, "symbolic-ref", "-q", "HEAD")
	if err != nil || branch != "refs/heads/"+w.Branch {
		return errors.New("task branch changed during verification")
	}
	last, err := head(ctx, w.Path)
	if err != nil || last != sha {
		return errors.New("task HEAD changed during verification")
	}
	return nil
}

// Commit checkpoints all non-ignored task changes. Unmodified checkouts
// return the existing head, making retries after an interrupted reply safe.
func (w Worktree) Commit(ctx context.Context, message string) (string, error) {
	if strings.TrimSpace(message) == "" || len(message) > 4096 || strings.ContainsRune(message, 0) {
		return "", errors.New("a nonempty commit message up to 4096 bytes is required")
	}
	current, err := w.reopen(ctx)
	if err != nil {
		return "", err
	}
	if err := w.conflicts(ctx); err != nil {
		return "", err
	}
	if _, err := git(ctx, w.Path, "add", "--all", "--", "."); err != nil {
		return "", err
	}
	diff, err := git(ctx, w.Path, "diff", "--cached", "--name-only", "--no-ext-diff", "-z")
	if err != nil {
		return "", err
	}
	if diff == "" {
		return current.SHA, w.Check(ctx, current.SHA)
	}
	if _, err := git(ctx, w.Path, "commit", "-m", message); err != nil {
		return "", fmt.Errorf("commit failed, verify worker Git identity, signing and hooks: %w", err)
	}
	sha, err := head(ctx, w.Path)
	if err != nil {
		return "", err
	}
	parent, err := git(ctx, w.Path, "rev-parse", "--verify", sha+"^")
	if err != nil || parent != current.SHA {
		return "", errors.New("unexpected concurrent commit; inspect task history")
	}
	if err := w.Check(ctx, sha); err != nil {
		return "", err
	}
	return sha, nil
}

// Cleanup removes only a private, clean, confirmed checkout. The branch,
// including any locally created commits, remains available to the operator.
func (w Worktree) Cleanup(ctx context.Context, sha string) error {
	if err := w.Check(ctx, sha); err != nil {
		return err
	}
	if sha != w.Base {
		if _, err := git(ctx, w.Repo, "merge-base", "--is-ancestor", sha, "HEAD"); err != nil {
			if err := w.published(ctx, sha); err != nil {
				return fmt.Errorf("preserving worktree with unconfirmed publication: %w", err)
			}
		}
	}
	return w.removeOwned(ctx, sha)
}

func (w Worktree) removeOwned(ctx context.Context, sha string) error {
	if err := w.clean(ctx, true); err != nil {
		return fmt.Errorf("preserving checkout including ignored files: %w", err)
	}
	if err := w.Check(ctx, sha); err != nil {
		return err
	}
	_, err := git(ctx, w.Repo, "worktree", "remove", "--", w.Path)
	return err
}
