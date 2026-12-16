package gitops

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var repoName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9_.-]{1,100}$`)

// ValidRepo accepts just a GitHub owner/name, never a URL or API path.
func ValidRepo(name string) bool {
	owner, project, _ := strings.Cut(name, "/")
	return repoName.MatchString(name) && !strings.HasSuffix(owner, "-") &&
		project != "." && project != ".." && !strings.HasSuffix(strings.ToLower(project), ".git")
}

func githubName(raw string) (string, error) {
	path, scp := strings.CutPrefix(raw, "git@github.com:")
	if !scp {
		u, err := url.Parse(raw)
		if err != nil || u.RawQuery != "" || u.Fragment != "" ||
			!(u.Scheme == "https" && u.User == nil && (u.Host == "github.com" || u.Host == "github.com:443") ||
				u.Scheme == "ssh" && u.User.String() == "git" && (u.Host == "github.com" || u.Host == "github.com:22")) {
			return "", errors.New("expected an HTTPS or SSH github.com origin without embedded credentials")
		}
		path = strings.TrimPrefix(u.EscapedPath(), "/")
	}
	path = strings.TrimSuffix(strings.TrimSuffix(path, "/"), ".git")
	if !ValidRepo(path) {
		return "", errors.New("invalid repository path in GitHub remote")
	}
	return path, nil
}

// Inspect the expanded URL Git actually uses. A pushurl may be distinct
// from the fetch URL, or have multiple destinations. Refuse either mismatch.
func origin(ctx context.Context, dir string, push bool) (string, error) {
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	raw, err := git(ctx, dir, append(args, "origin")...)
	if err != nil {
		return "", err
	}
	if strings.ContainsAny(raw, "\n\r") {
		return "", errors.New("expected a single origin destination")
	}
	return githubName(raw)
}

func remoteSHA(ctx context.Context, dir, ref string) (string, error) {
	row, err := git(ctx, dir, "ls-remote", "--exit-code", "origin", ref)
	if err != nil {
		return "", err
	}
	id, name, ok := strings.Cut(row, "\t")
	if !ok || !validSHA(id) || name != ref {
		return "", errors.New("remote ref resolution was ambiguous")
	}
	return id, nil
}

func (w Worktree) published(ctx context.Context, sha string) error {
	if _, err := origin(ctx, w.Path, false); err != nil {
		return err
	}
	return w.confirmHead(ctx, sha)
}

func (w Worktree) confirmHead(ctx context.Context, sha string) error {
	remote, err := remoteSHA(ctx, w.Path, "refs/heads/"+w.Branch)
	if err != nil {
		return err
	}
	if remote != sha {
		return errors.New("remote task branch differs from tested SHA")
	}
	return nil
}

// Push sends the tested object ID, never a moving local branch. No force,
// mirror, implicit tags or recursive submodule publication is permitted.
func (w Worktree) Push(ctx context.Context, repo, sha string) error {
	if !ValidRepo(repo) || sha == w.Base {
		return errors.New("GitHub repo and a changed task commit are required")
	}
	if err := w.Check(ctx, sha); err != nil {
		return err
	}
	for _, push := range []bool{false, true} {
		name, err := origin(ctx, w.Path, push)
		if err != nil {
			return err
		}
		if !strings.EqualFold(name, repo) {
			return errors.New("origin does not match the registered project")
		}
	}
	return w.pushOrigin(ctx, sha)
}

func (w Worktree) pushOrigin(ctx context.Context, sha string) error {
	if _, err := git(ctx, w.Path, "-c", "remote.origin.mirror=false", "push", "--no-follow-tags", "--recurse-submodules=no",
		"origin", sha+":refs/heads/"+w.Branch); err != nil {
		return fmt.Errorf("push failed; check branch divergence and worker Git permissions: %w", err)
	}
	if err := w.confirmHead(ctx, sha); err != nil {
		return err
	}
	return w.Check(ctx, sha)
}

func remoteBranch(s string) string {
	for _, prefix := range []string{"refs/remotes/origin/", "refs/heads/", "origin/"} {
		if branch, ok := strings.CutPrefix(s, prefix); ok {
			return branch
		}
	}
	return s
}

// Fetch resolves and fetches an exact remote base without merging or
// switching branches in the user's checkout.
func Fetch(ctx context.Context, repoDir, repo, base string) (string, error) {
	if !ValidRepo(repo) {
		return "", errors.New("invalid GitHub repository")
	}
	dir, _, err := checkout(ctx, repoDir)
	if err != nil {
		return "", err
	}
	name, err := origin(ctx, dir, false)
	if err != nil || !strings.EqualFold(name, repo) {
		return "", errors.New("origin does not match the registered GitHub project")
	}
	return fetchOrigin(ctx, dir, base)
}

func fetchOrigin(ctx context.Context, dir, base string) (string, error) {
	ref := "HEAD"
	if base != "" && base != "HEAD" {
		base = remoteBranch(base)
		if !validBranch(base) {
			return "", errors.New("invalid remote branch")
		}
		ref = "refs/heads/" + base
	}
	id, err := remoteSHA(ctx, dir, ref)
	if err != nil {
		return "", err
	}
	if _, err := git(ctx, dir, "fetch", "--no-tags", "--no-write-fetch-head", "--no-recurse-submodules", "origin", id); err != nil {
		return "", fmt.Errorf("fetch verified base: %w", err)
	}
	return resolveBase(ctx, dir, id)
}
