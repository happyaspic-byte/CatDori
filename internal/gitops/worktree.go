package gitops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	taskName   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,159}$`)
	commitID   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	branchName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$`)
)

func validSHA(s string) bool {
	return commitID.MatchString(s) && s != strings.Repeat("0", 40)
}

func validBranch(s string) bool {
	if !branchName.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, ".") {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	return true
}

func canonical(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n") {
		return "", errors.New("expected an absolute directory path")
	}
	return filepath.EvalSymlinks(path)
}

func checkout(ctx context.Context, path string) (string, string, error) {
	path, err := canonical(path)
	if err != nil {
		return "", "", err
	}
	s, err := git(ctx, path, "rev-parse", "--path-format=absolute", "--show-toplevel", "--git-common-dir")
	if err != nil {
		return "", "", err
	}
	dir, common, ok := strings.Cut(s, "\n")
	top, err := canonical(dir)
	if !ok || err != nil || top != path {
		return "", "", errors.New("project must be a Git checkout root")
	}
	common, err = canonical(common)
	return path, common, err
}

func head(ctx context.Context, path string) (string, error) {
	id, err := git(ctx, path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", err
	}
	if !validSHA(id) {
		return "", errors.New("expected a Git SHA-1 commit")
	}
	return id, nil
}

func resolveBase(ctx context.Context, repo, base string) (string, error) {
	if base == "" {
		base = "HEAD"
	}
	if base != "HEAD" && !validSHA(base) {
		if !validBranch(base) {
			return "", errors.New("invalid base branch")
		}
		switch {
		case strings.HasPrefix(base, "origin/"):
			base = "refs/remotes/" + base
		case !strings.HasPrefix(base, "refs/heads/") && !strings.HasPrefix(base, "refs/remotes/origin/"):
			base = "refs/heads/" + base
		}
	}
	id, err := git(ctx, repo, "rev-parse", "--verify", "--end-of-options", base+"^{commit}")
	if err != nil || !validSHA(id) {
		return "", errors.New("base commit not found; check branch name or fetch it on the worker")
	}
	return id, nil
}

func location(ctx context.Context, repoDir, treeRoot, taskID string, create bool) (Worktree, error) {
	var w Worktree
	if !taskName.MatchString(taskID) {
		return w, errors.New("invalid task ID")
	}
	repo, _, err := checkout(ctx, repoDir)
	if err != nil {
		return w, err
	}
	// Reject nested storage before creating the directory, including through
	// symlinks in existing ancestors.
	if !filepath.IsAbs(treeRoot) {
		return w, errors.New("expected an absolute worktree storage root")
	}
	path := filepath.Clean(treeRoot)
	for {
		ancestor, err := canonical(path)
		if err == nil {
			if rel, e := filepath.Rel(repo, ancestor); e == nil && (rel == "." || filepath.IsLocal(rel)) {
				return w, errors.New("worktree storage must be outside the project")
			}
			break
		}
		if !os.IsNotExist(err) || !create || filepath.Dir(path) == path {
			return w, err
		}
		path = filepath.Dir(path)
	}
	if create {
		if err := os.MkdirAll(treeRoot, 0700); err != nil {
			return w, err
		}
	}
	root, err := canonical(treeRoot)
	if err != nil {
		return w, err
	}
	return Worktree{Repo: repo, Path: filepath.Join(root, "wt-"+taskID), Branch: "catdori/" + taskID}, nil
}

// A receipt in Git's private per-worktree directory persists the creation
// commit. A path or a branch name alone never authorizes reuse or deletion.
func (w Worktree) receipt(ctx context.Context) (string, error) {
	repo, project, err := checkout(ctx, w.Repo)
	if err != nil || repo != w.Repo {
		return "", errors.New("registered project root changed")
	}
	path, common, err := checkout(ctx, w.Path)
	if err != nil || path != w.Path || project != common || path == repo {
		return "", errors.New("task path is not a linked checkout of this project")
	}
	branch, err := git(ctx, path, "symbolic-ref", "-q", "HEAD")
	if err != nil || !strings.HasPrefix(w.Branch, "catdori/") || branch != "refs/heads/"+w.Branch {
		return "", errors.New("task branch changed or is detached")
	}
	gitdir, err := git(ctx, path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	admin, err := canonical(gitdir)
	if err != nil || filepath.Dir(admin) != filepath.Join(common, "worktrees") {
		return "", errors.New("invalid linked worktree metadata")
	}
	pointer, err := os.ReadFile(filepath.Join(admin, "gitdir"))
	if err != nil {
		return "", err
	}
	dotgit := strings.TrimSuffix(string(pointer), "\n")
	if !filepath.IsAbs(dotgit) {
		dotgit = filepath.Join(admin, dotgit)
	}
	if filepath.Clean(dotgit) != filepath.Join(path, ".git") {
		return "", errors.New("worktree registration mismatch")
	}
	return filepath.Join(admin, "catdori-base"), nil
}

func (w Worktree) reopen(ctx context.Context) (Worktree, error) {
	file, err := w.receipt(ctx)
	if err != nil {
		return Worktree{}, err
	}
	record, err := os.ReadFile(file)
	if err != nil {
		return Worktree{}, errors.New("unrecognized worktree, preserved for manual inspection")
	}
	base, branch, ok := strings.Cut(string(record), "\n")
	if !ok || !validSHA(base) || branch != w.Branch || (w.Base != "" && base != w.Base) {
		return Worktree{}, errors.New("task worktree ownership mismatch")
	}
	sha, err := head(ctx, w.Path)
	if err != nil {
		return Worktree{}, err
	}
	if sha != base {
		if _, err := git(ctx, w.Path, "merge-base", "--is-ancestor", base, sha); err != nil {
			return Worktree{}, errors.New("task history no longer contains its original base")
		}
	}
	w.Base, w.SHA = base, sha
	return w, nil
}

// Open reopens an existing checkout, preserving interrupted edits. It never
// creates a new checkout when a requested task has disappeared.
func Open(ctx context.Context, repoDir, treeRoot, taskID string) (Worktree, error) {
	w, err := location(ctx, repoDir, treeRoot, taskID, false)
	if err != nil {
		return Worktree{}, err
	}
	return w.reopen(ctx)
}

// Prepare creates a fresh task branch or returns the existing owned checkout.
// The initial base may be HEAD, a local or origin branch, or a commit SHA.
// No pull, checkout, stash or reset is performed in the project's checkout.
func Prepare(ctx context.Context, repoDir, treeRoot, taskID, base string) (Worktree, error) {
	w, err := location(ctx, repoDir, treeRoot, taskID, true)
	if err != nil {
		return Worktree{}, err
	}
	if _, err := os.Lstat(w.Path); err == nil {
		return w.reopen(ctx)
	} else if !os.IsNotExist(err) {
		return Worktree{}, err
	}
	w.Base, err = resolveBase(ctx, w.Repo, base)
	if err != nil {
		return Worktree{}, err
	}
	if _, err := git(ctx, w.Repo, "worktree", "add", "--no-track", "-b", w.Branch, w.Path, w.Base); err != nil {
		return Worktree{}, fmt.Errorf("worktree creation failed, check for an existing branch: %w", err)
	}
	file, err := w.receipt(ctx)
	if err != nil {
		return Worktree{}, err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return Worktree{}, err
	}
	_, writeErr := f.WriteString(w.Base + "\n" + w.Branch)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return Worktree{}, err
	}
	return w.reopen(ctx)
}
