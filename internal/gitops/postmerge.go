package gitops

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// Verify remote reachability again on the worker. Never check out the
// operator's main branch, even when testing the post-merge result.
func mergedHead(ctx context.Context, repoDir, repo, mergeSHA string, base []string) (string, error) {
	if !validSHA(mergeSHA) || len(base) > 1 {
		return "", errors.New("expected a full merge commit and at most one target branch")
	}
	branch := ""
	if len(base) > 0 {
		branch = base[0]
	}
	target, err := Fetch(ctx, repoDir, repo, branch)
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, repoDir, "merge-base", "--is-ancestor", mergeSHA, target); err != nil {
		return "", errors.New("merge commit is not verifiable on the target branch")
	}
	return target, nil
}

// Regression runs the configured tests against the actual target commit,
// independently of later changes on that branch. Keep the checkout under
// regression-<taskID> for inspection and normal explicit Cleanup.
func Regression(ctx context.Context, repoDir, treeRoot, taskID, repo, mergeSHA string, argv []string, base ...string) (TestResult, error) {
	if _, err := mergedHead(ctx, repoDir, repo, mergeSHA, base); err != nil {
		return TestResult{}, err
	}
	w, err := Prepare(ctx, repoDir, treeRoot, "regression-"+taskID, mergeSHA)
	if err != nil {
		return TestResult{}, err
	}
	return w.Verify(ctx, mergeSHA, argv)
}

// Rollback creates a compensating commit on a new reviewable branch. A
// target branch is never directly modified. Only revert a two-parent merge
// tied to this task. Squash/rebase merges require explicit operator review.
func Rollback(ctx context.Context, repoDir, treeRoot, taskID, repo, mergeSHA string, base ...string) (Worktree, error) {
	target, err := mergedHead(ctx, repoDir, repo, mergeSHA, base)
	if err != nil {
		return Worktree{}, err
	}
	return revertTask(ctx, repoDir, treeRoot, taskID, mergeSHA, target)
}

func revertTask(ctx context.Context, repoDir, treeRoot, taskID, mergeSHA, target string) (Worktree, error) {
	if !taskName.MatchString(taskID) || !validSHA(mergeSHA) || !validSHA(target) {
		return Worktree{}, errors.New("invalid rollback arguments")
	}
	line, err := git(ctx, repoDir, "rev-list", "--parents", "-n", "1", mergeSHA)
	if err != nil {
		return Worktree{}, err
	}
	parents := strings.Fields(line)
	task, err := resolveBase(ctx, repoDir, "catdori/"+taskID)
	if err != nil || len(parents) != 3 || parents[2] != task {
		return Worktree{}, errors.New("rollback requires a merge commit whose second parent is the local task head")
	}
	w, err := Prepare(ctx, repoDir, treeRoot, "rollback-"+taskID, target)
	if err != nil {
		return Worktree{}, err
	}
	if err := w.Check(ctx, w.SHA); err != nil {
		return w, err
	}
	// A retry can reopen a committed revert whose verification failed.
	// Only reuse that revert if it still starts at the current target.
	if w.Base != target {
		return w, errors.New("target branch changed before rollback, inspect retained checkout")
	}
	message := "Revert CatDori merge " + mergeSHA
	if w.SHA != w.Base {
		record, err := git(ctx, w.Path, "log", "-1", "--format=%P%n%s", w.SHA)
		if err != nil || record != w.Base+"\n"+message {
			return w, errors.New("existing rollback branch has unexpected changes")
		}
		return w, nil
	}
	if _, err := git(ctx, w.Path, "revert", "--no-commit", "-m", "1", mergeSHA); err != nil {
		return w, fmt.Errorf("revert failed, inspect retained checkout for conflicts: %w", err)
	}
	// Commit only the index prepared by revert. It can legitimately leave
	// REVERT_HEAD, which an ordinary task checkpoint must reject.
	if _, err := git(ctx, w.Path, "commit", "-m", message); err != nil {
		return w, fmt.Errorf("commit rollback: %w", err)
	}
	w.SHA, err = head(ctx, w.Path)
	if err != nil {
		return w, err
	}
	return w, w.Check(ctx, w.SHA)
}

// CleanupMerged also works after GitHub auto-deletes a merged source
// branch. Require the published task head to be on the current target and
// the regression to have used an unmodified checkout on the same history.
func CleanupMerged(ctx context.Context, repoDir, treeRoot, taskID, repo, sha, base string) error {
	target, err := mergedHead(ctx, repoDir, repo, sha, []string{base})
	if err != nil {
		return err
	}
	return cleanPair(ctx, repoDir, treeRoot, taskID, sha, target)
}

func cleanPair(ctx context.Context, repoDir, treeRoot, taskID, sha, target string) error {
	w, err := Open(ctx, repoDir, treeRoot, taskID)
	if err != nil {
		return err
	}
	if err := w.Check(ctx, sha); err != nil {
		return err
	}
	regression, err := Open(ctx, repoDir, treeRoot, "regression-"+taskID)
	if err != nil {
		return err
	}
	if err := regression.Check(ctx, regression.Base); err != nil {
		return err
	}
	for _, pair := range [][2]string{{sha, regression.Base}, {regression.Base, target}} {
		if _, err := git(ctx, repoDir, "merge-base", "--is-ancestor", pair[0], pair[1]); err != nil {
			return errors.New("retaining checkout; task or regression head is not on the published history")
		}
	}
	// If a test left ignored files behind, retain both checkouts so the
	// operator can inspect them together and retry cleanup after moving them.
	if err := errors.Join(w.clean(ctx, true), regression.clean(ctx, true)); err != nil {
		return fmt.Errorf("preserving checkouts including ignored files: %w", err)
	}
	return errors.Join(regression.removeOwned(ctx, regression.Base), w.removeOwned(ctx, sha))
}
