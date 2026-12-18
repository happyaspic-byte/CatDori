package worker

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	hostPart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	safeID   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// Validate accepts one OpenSSH destination. Select the port and identity via
// an operator-managed SSH config alias. Never treat fields as command options.
func Validate(t Target) error {
	if t.Host != "" {
		user, host, hasUser := strings.Cut(t.Host, "@")
		if !hasUser {
			host = user
		}
		if len(t.Host) > 320 || hasUser && !hostPart.MatchString(user) ||
			!hostPart.MatchString(host) && net.ParseIP(host) == nil {
			return errors.New("expected an SSH destination such as user@host")
		}
		if err := validateRemoteRoot(t.Root); err != nil {
			return err
		}
		if t.StateDir != "" || t.OMP != "" || t.SuperkitPath != "" {
			return errors.New("configure remote executables and state on the worker")
		}
	} else if t.Root != "" && !filepath.IsAbs(t.Root) {
		return errors.New("expected an absolute worker root")
	}
	return nil
}

func validateRemoteRoot(root string) error {
	if !path.IsAbs(root) || path.Clean(root) == "/" || strings.ContainsAny(root, "\r\n\x00") {
		return errors.New("SSH worker requires a dedicated absolute root")
	}
	return nil
}

func directory(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("expected an absolute directory")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", fmt.Errorf("resolve worker directory: %w", err)
	}
	st, err := os.Stat(real)
	if err != nil || !st.IsDir() {
		return "", errors.New("expected a worker directory")
	}
	return real, nil
}

func inside(root, name string) bool {
	rel, err := filepath.Rel(root, name)
	return err == nil && filepath.IsLocal(rel)
}

func projectPath(root, dir string) (string, error) {
	if root == "" {
		// Local registrations already carry the canonical path. Do not
		// follow a symlink installed after project registration.
		real, err := directory(dir)
		if err == nil && real != filepath.Clean(dir) {
			return "", errors.New("local project path changed since registration")
		}
		return real, err
	}
	base, err := directory(root)
	if err != nil {
		return "", err
	}
	if filepath.Dir(base) == base {
		return "", errors.New("worker root cannot be a filesystem root")
	}
	// The configured root can itself be a symlink. Below that boundary
	// allow only the real path, so two project names cannot address the
	// same working directory via an in-tree alias.
	if filepath.IsAbs(dir) {
		rel, err := filepath.Rel(root, dir)
		if err != nil || !filepath.IsLocal(rel) {
			rel, err = filepath.Rel(base, dir)
			if err != nil {
				return "", err
			}
		}
		dir = rel
	}
	if !filepath.IsLocal(dir) {
		return "", errors.New("project path is outside worker root")
	}
	expected := filepath.Join(base, dir)
	real, err := directory(expected)
	if err != nil {
		return "", err
	}
	if !inside(base, real) {
		return "", errors.New("project path is outside worker root")
	}
	if real != expected {
		return "", errors.New("project path below the worker root must not contain symlinks")
	}
	return real, nil
}

func privateDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", errors.New("expected an absolute worker state path")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	return existingPrivateDir(dir)
}

func existingPrivateDir(dir string) (string, error) {
	info, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return "", errors.New("worker state directory is missing")
	}
	if err != nil || !info.IsDir() || !private(info) {
		return "", errors.New("worker state must be a private directory owned by this account")
	}
	return directory(dir)
}

func defaults(t Target) (Target, error) {
	if t.OMP == "" {
		t.OMP = os.Getenv("CATDORI_WORKER_OMP")
	}
	if t.OMP == "" {
		t.OMP = "omp"
	}
	if t.SuperkitPath == "" {
		t.SuperkitPath = os.Getenv("CATDORI_SUPERKIT_PATH")
	}
	if t.StateDir == "" {
		t.StateDir = os.Getenv("CATDORI_WORKER_STATE")
	}
	if t.StateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return t, err
		}
		t.StateDir = filepath.Join(home, ".catdori", "worker")
	}
	var err error
	t.StateDir, err = privateDir(t.StateDir)
	return t, err
}

// A project path is resolved and scoped twice: on admission and when the
// detached child acquires the attempt. Only the resolved path is reused.
type assignment struct {
	Job                          Job
	Root, Project, OMP, Superkit string
}

func admit(t Target, j Job) (assignment, error) {
	var a assignment
	if !safeID.MatchString(j.ID) || !safeID.MatchString(j.TaskID) || j.Dir == "" {
		return a, errors.New("invalid attempt ID, task ID or project")
	}
	if j.TimeoutSec < 0 || j.TimeoutSec > 365*24*3600 || j.MaxAgents < 0 ||
		j.MaxCost < 0 || math.IsNaN(j.MaxCost) || math.IsInf(j.MaxCost, 0) ||
		j.TurnBudget < 0 || math.IsNaN(j.TurnBudget) || math.IsInf(j.TurnBudget, 0) {
		return a, errors.New("invalid worker limit")
	}
	if j.ReviewPart != nil && (j.Mode != "review" || *j.ReviewPart != (ReviewPart{}) && !j.ReviewPart.Valid()) {
		return a, errors.New("invalid split review request")
	}
	switch j.Mode {
	case "", "run":
		if (j.Fetch || j.Commit || len(j.Test) != 0) && !j.Worktree {
			return a, errors.New("git operations require an isolated checkout")
		}
		if j.ReadOnly && (j.Commit || len(j.Test) != 0) {
			return a, errors.New("a read-only step cannot commit or test")
		}
	case "verify", "regression", "rollback":
		if len(j.Test) == 0 {
			return a, errors.New("git verification requires test argv")
		}
	case "review", "push", "cleanup":
	default:
		return a, errors.New("unsupported worker mode")
	}
	if j.Mode != "" && j.Mode != "run" && j.SHA == "" {
		return a, errors.New("worker operation requires an exact commit")
	}
	if (j.Mode == "" || j.Mode == "run" || j.Mode == "review") && strings.TrimSpace(j.Prompt) == "" {
		return a, errors.New("worker requires a prompt")
	}
	p, err := projectPath(t.Root, j.Dir)
	if err != nil {
		return a, err
	}
	if inside(p, t.StateDir) || inside(t.StateDir, p) {
		return a, errors.New("the project must be separate from worker state")
	}
	a = assignment{Job: j, Root: t.Root, Project: p, OMP: t.OMP}
	if j.Superkit {
		a.Superkit = t.SuperkitPath
	}
	return a, nil
}

func digest(data []byte) string {
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

// Scope transcript lookup by project, logical lane and tree. A review never
// inherits the writer's transcript, even with a mistakenly reused session.
func (a assignment) sessionKey() string {
	j := a.Job
	id := j.Session
	if id == "" {
		id = j.ID
	}
	scope := "main"
	if j.Worktree {
		scope = "tree:" + j.TaskID
	}
	if j.Mode == "review" {
		scope = "review:" + j.TaskID + ":" + j.SHA
	}
	return digest([]byte(a.Project + "\x00" + scope + "\x00" + id))
}
