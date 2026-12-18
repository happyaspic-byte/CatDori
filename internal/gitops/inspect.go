package gitops

import (
	"context"
	"errors"
	"strings"
)

type inspecting struct{}

// Inspection describes two committed trees. It says nothing about files a
// user may have edited, built or ignored in the checkout after the commit.
type Inspection struct {
	Path         string `json:"path"`
	Base         string `json:"base"`
	Head         string `json:"head"`
	ChangedFiles int    `json:"changed_files"`
}

// Inspect reopens the worker registration without running status, index
// refreshes, project tests or filters. Do not include file names or contents.
func Inspect(ctx context.Context, project, root, taskID string) (*Inspection, error) {
	ctx = context.WithValue(ctx, inspecting{}, true)
	w, err := Open(ctx, project, root, taskID)
	if err != nil {
		return nil, err
	}
	names, err := git(ctx, w.Path, "diff-tree", "-r", "--name-only", "-z", "--no-commit-id",
		"--no-renames", "--no-ext-diff", "--no-textconv", "--ignore-submodules=none", w.Base, w.SHA, "--")
	if err != nil {
		return nil, err
	}
	if current, err := w.reopen(ctx); err != nil || current != w {
		return nil, errors.New("task worktree changed during inspection")
	}
	return &Inspection{Path: w.Path, Base: w.Base, Head: w.SHA, ChangedFiles: strings.Count(names, "\x00")}, nil
}
