package cli

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// Expose only diagnostic fields. A writer's final message can include
// unverified results, and project test arguments can contain secrets.
type taskInspection struct {
	ID                  string              `json:"id"`
	Project             string              `json:"project"`
	WorkerID            string              `json:"worker_id"`
	Status              string              `json:"status"`
	Progress            int                 `json:"progress"`
	Branch              string              `json:"branch"`
	Commit              string              `json:"commit"`
	WriterCommitted     bool                `json:"writer_committed"`
	TestConfigured      bool                `json:"test_configured"`
	TestMatchesCommit   bool                `json:"test_matches_commit"`
	ReviewMatchesCommit bool                `json:"review_matches_commit"`
	ReviewProgress      *hub.ReviewProgress `json:"review_progress,omitempty"`
	Worktree            *gitops.Inspection  `json:"worktree,omitempty"`
	WorktreeStatus      string              `json:"worktree_status"`
}

type commitEvidence struct {
	Author    string             `json:"author"`
	Reviewer  string             `json:"reviewer"`
	TestSHA   string             `json:"test_sha"`
	ReviewSHA string             `json:"review_sha"`
	Test      *gitops.TestResult `json:"test"`
}

func (c *client) inspectCommand() *cobra.Command {
	var pathOnly bool
	inspect := cmd("inspect ID", "Show recorded commit, verification and local worktree details", cobra.ExactArgs(1), func(cmd *cobra.Command, args []string) error {
		report, err := c.inspectTask(cmd.Context(), args[0])
		if err != nil {
			return err
		}
		if pathOnly {
			path, err := report.path()
			if err != nil {
				return err
			}
			return c.emit(path)
		}
		return c.emit(report)
	})
	inspect.Flags().BoolVar(&pathOnly, "path", false, "print only the local worktree path when HEAD matches the task commit")
	return inspect
}

func (r taskInspection) path() (string, error) {
	if r.Worktree == nil || r.Commit == "" || r.Worktree.Head != r.Commit {
		return "", errors.New(r.WorktreeStatus)
	}
	return r.Worktree.Path, nil
}

func (c *client) inspectTask(ctx context.Context, id string) (taskInspection, error) {
	get := func(route string, dest any) error {
		data, err := c.request(ctx, "GET", route, nil)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, dest)
	}
	var r taskInspection
	if u, err := uuid.Parse(id); err != nil || id != u.String() {
		return r, errors.New("expected a task ID")
	}
	var t hub.Task
	var p hub.Project
	var e commitEvidence
	if err := get("tasks/"+id, &t); err != nil {
		return r, err
	}
	if u, err := uuid.Parse(t.ProjectID); err != nil || t.ProjectID != u.String() || t.ID != id {
		return r, errors.New("invalid task information from hub")
	}
	if err := get("projects/"+t.ProjectID, &p); err != nil {
		return r, err
	}
	if p.ID != t.ProjectID {
		return r, errors.New("task project mismatch")
	}
	if err := get("tasks/"+id+"/evidence", &e); err != nil {
		return r, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return inspectSummary(ctx, c.home, t, p, e), nil
}

func inspectSummary(ctx context.Context, home string, t hub.Task, p hub.Project, e commitEvidence) taskInspection {
	r := taskInspection{
		ID: t.ID, Project: redact.Text(p.Name), WorkerID: t.WorkerID, Status: t.Status, Progress: t.Progress,
		Branch: t.Branch, Commit: t.Commit, WriterCommitted: t.Commit != "" && e.Author != "", ReviewProgress: t.ReviewProgress,
	}
	r.TestConfigured = len(p.Test) > 0
	r.TestMatchesCommit = t.Commit != "" && e.TestSHA == t.Commit && e.Test != nil && e.Test.SHA == t.Commit &&
		e.Test.Passed && e.Test.ExitCode == 0 && e.Test.OutputSHA256 != "" && r.TestConfigured &&
		e.Test.CommandSHA256 == instance.Digest(strings.Join(p.Test, "\x00"))
	r.ReviewMatchesCommit = r.WriterCommitted && e.ReviewSHA == t.Commit && e.Reviewer != "" && e.Reviewer != e.Author
	if progress := t.ReviewProgress; progress != nil && (!progress.Complete || progress.Approved != progress.Parts) {
		r.ReviewMatchesCommit = false
	}
	switch {
	case r.WorkerID == "":
		r.WorktreeStatus = "No assigned worker."
	case r.WorkerID != "local":
		r.WorktreeStatus = "Remote worker. Check the task branch on that worker."
	case !p.Worktree && r.Branch == "":
		r.WorktreeStatus = "No managed worktree for this task."
	case r.Branch != "" && r.Branch != "catdori/"+r.ID:
		r.WorktreeStatus = "Task branch does not match the expected name."
	default:
		w, err := worker.InspectLocalWorktree(ctx, filepath.Join(home, "worker"), p.Path, r.ID)
		switch {
		case err != nil:
			r.WorktreeStatus = "Worktree missing or registration changed. Check git worktree list in the original project."
		case r.Commit == "":
			r.WorktreeStatus = "No task commit recorded. Check for unfinished edits."
		case w.Head != r.Commit:
			r.WorktreeStatus = "HEAD differs from the recorded task commit. Inspect changes before retrying."
		default:
			r.WorktreeStatus = "HEAD matches the task commit. Uncommitted and ignored files were not checked."
		}
		r.Worktree = w
	}
	return r
}
