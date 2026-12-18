package worker

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
)

func treeRoot(stateDir, project string) string {
	return filepath.Join(stateDir, "trees", digest([]byte(project)))
}

// InspectLocalWorktree uses the local worker's existing storage only. Unlike
// dispatch it must not initialize worker state or prepare a new checkout.
func InspectLocalWorktree(ctx context.Context, stateDir, project, taskID string) (*gitops.Inspection, error) {
	stateDir, err := existingPrivateDir(stateDir)
	if err != nil {
		return nil, err
	}
	project, err = projectPath("", project)
	if err != nil {
		return nil, err
	}
	if inside(project, stateDir) || inside(stateDir, project) {
		return nil, errors.New("the project must be separate from worker state")
	}
	root := treeRoot(stateDir, project)
	if real, err := existingPrivateDir(root); err != nil || real != root {
		return nil, errors.New("task worktree storage missing or changed")
	}
	return gitops.Inspect(ctx, project, root, taskID)
}
