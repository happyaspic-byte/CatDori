package worker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

func (l *ledger) run(parent context.Context, a assignment) (Snapshot, error) {
	timeout := time.Duration(a.Job.TimeoutSec) * time.Second
	if timeout == 0 {
		timeout = 24 * time.Hour
	}
	timed, stop := context.WithTimeout(parent, timeout)
	defer stop()
	ctx, cancel := context.WithCancelCause(timed)
	defer cancel(nil)
	// A send only completes when the OMP loop receives the control. A
	// buffered channel could acknowledge messages after the loop returned.
	inbox := make(chan omp.Control)
	done := make(chan struct{})
	go func() {
		defer close(done)
		cancel(l.monitor(ctx, a.Job.ID, inbox))
	}()
	var s Snapshot
	err := l.perform(ctx, a, &s, inbox)
	if err != nil && context.Cause(ctx) != nil {
		err = context.Cause(ctx)
	}
	cancel(nil)
	<-done
	return s, err
}

// enter is a cancellation checkpoint before each phase, including each
// potential side effect. A cancellation cannot reverse an already pushed SHA.
func (l *ledger) enter(ctx context.Context, id, stage string) error {
	ts := now()
	r, err := l.db.ExecContext(ctx, `UPDATE attempts SET stage=?,heartbeat=?,progress=?
		WHERE id=? AND state='running' AND cancel=0`, stage, ts, ts, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return errCanceled
	}
	return nil
}

func (l *ledger) perform(ctx context.Context, a assignment, s *Snapshot, inbox <-chan omp.Control) error {
	j := a.Job
	project, err := projectPath(a.Root, j.Dir)
	if err != nil || project != a.Project {
		return errors.New("worker project changed after dispatch")
	}
	// Use a worker-derived storage root per repository. A hub cannot pass
	// arbitrary worktree/session paths in a task or a follow-up operation.
	if j.Mode == "" || j.Mode == "run" {
		if !j.Worktree {
			return l.turn(ctx, a, project, s, inbox)
		}
	}
	trees, err := privateDir(filepath.Join(l.dir, "trees", digest([]byte(project))))
	if err != nil {
		return err
	}
	stage := j.Mode
	if stage == "" || stage == "run" {
		stage = "prepare"
	}
	if err := l.enter(ctx, j.ID, stage); err != nil {
		return err
	}
	switch j.Mode {
	case "regression":
		test, err := gitops.Regression(ctx, project, trees, j.TaskID, j.Repo, j.SHA, j.Test, j.Base)
		s.Test, s.SHA = &test, test.SHA
		return err
	case "rollback":
		s.Worktree, err = gitops.Rollback(ctx, project, trees, j.TaskID, j.Repo, j.SHA, j.Base)
		if err != nil {
			return err
		}
		s.SHA = s.Worktree.SHA
		return l.verify(ctx, j, s)
	case "", "run":
		s.Worktree, err = prepare(ctx, j, project, trees)
		if err != nil {
			return err
		}
		if err := l.turn(ctx, a, s.Worktree.Path, s, inbox); err != nil {
			return err
		}
		if j.Commit {
			if err := l.enter(ctx, j.ID, "commit"); err != nil {
				return err
			}
			s.SHA, err = s.Worktree.Commit(ctx, "CatDori task "+j.TaskID)
			if err != nil {
				return err
			}
			s.Worktree.SHA = s.SHA
		} else {
			s.SHA = s.Worktree.SHA
		}
		if len(j.Test) != 0 {
			return l.verify(ctx, j, s)
		}
		return nil
	}

	s.Worktree, err = gitops.Open(ctx, project, trees, j.TaskID)
	if err != nil {
		return err
	}
	s.SHA = s.Worktree.SHA
	if err := s.Worktree.Check(ctx, j.SHA); err != nil {
		return err
	}
	switch j.Mode {
	case "review":
		diff, err := s.Worktree.ReviewContext(ctx, j.SHA)
		if err != nil {
			return err
		}
		a.Job.Prompt += "\n" + diff
		if err := l.turn(ctx, a, s.Worktree.Path, s, inbox); err != nil {
			return err
		}
		// A verdict cannot cover a changed checkout.
		return s.Worktree.Check(ctx, j.SHA)
	case "verify":
		return l.verify(ctx, j, s)
	case "push":
		return s.Worktree.Push(ctx, j.Repo, j.SHA)
	case "cleanup":
		if j.Repo != "" {
			return gitops.CleanupMerged(ctx, project, trees, j.TaskID, j.Repo, j.SHA, j.Base)
		}
		return s.Worktree.Cleanup(ctx, j.SHA)
	}
	return errors.New("unexpected worker operation")
}

func prepare(ctx context.Context, j Job, project, trees string) (gitops.Worktree, error) {
	base := j.Base
	if j.Fetch {
		if existing, err := gitops.Open(ctx, project, trees, j.TaskID); err == nil {
			return existing, nil
		}
		var err error
		base, err = gitops.Fetch(ctx, project, j.Repo, base)
		if err != nil {
			return gitops.Worktree{}, err
		}
	}
	return gitops.Prepare(ctx, project, trees, j.TaskID, base)
}

func (l *ledger) verify(ctx context.Context, j Job, s *Snapshot) error {
	if err := l.enter(ctx, j.ID, "verify"); err != nil {
		return err
	}
	test, err := s.Worktree.Verify(ctx, s.SHA, j.Test)
	s.Test = &test
	return err
}

func (l *ledger) turn(ctx context.Context, a assignment, dir string, s *Snapshot, inbox <-chan omp.Control) error {
	j := a.Job
	openSession := privateDir
	if j.RequireHistory {
		openSession = existingPrivateDir
	}
	session, err := openSession(filepath.Join(l.dir, "sessions", a.sessionKey()))
	if err != nil {
		return fmt.Errorf("open OMP session history: %w", err)
	}
	if err := l.enter(ctx, j.ID, "omp"); err != nil {
		return err
	}
	s.Result, err = omp.Run(ctx, omp.Request{
		Executable: a.OMP, Dir: dir, SessionDir: session, SessionID: a.sessionKey(), RequireHistory: j.RequireHistory,
		Prompt: j.Prompt, Model: j.Model, AllowedModels: j.AllowedModels, Thinking: j.Thinking, Images: j.Images,
		Workflow: j.Workflow, SuperkitPath: a.Superkit, ApprovalMode: j.ApprovalMode,
		AutoApprove: j.AutoApprove && j.Mode == "run" && !j.ReadOnly,
		MaxCost:     j.MaxCost, TurnBudget: j.TurnBudget, MaxAgents: j.MaxAgents, ReadOnly: j.ReadOnly || j.Mode == "review",
	}, func(e omp.Event) error {
		e.Text = redact.Text(e.Text)
		return l.appendEvent(ctx, j.ID, e)
	}, inbox)
	if err != nil {
		return err
	}
	// Close the interactive stage before any post-turn Git operation.
	return l.enter(ctx, j.ID, "finalize")
}
