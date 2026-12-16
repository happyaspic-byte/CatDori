package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func approved(text, reference string) bool {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return reference != "" && strings.TrimSpace(lines[len(lines)-1]) == "CATDORI_APPROVE "+reference
}

func (q *transaction) verify(t *Task, a *planStep, p Project, s worker.Snapshot) error {
	e, _ := get[evidence](q, "evidence", t.ID)
	switch a.Mode {
	case "run":
		if a.ReadOnly || !p.Worktree {
			if strings.TrimSpace(s.Result.Text) == "" {
				return errors.New("no final result was delivered")
			}
			if a.independent(*t) {
				if p.Worktree || e.Author == "" || a.SessionID == "" || a.SessionID == e.Author || !approved(s.Result.Text, t.ID) {
					return errors.New("independent reviewer did not approve this workspace task; inspect the review transcript")
				}
				e.Reviewer = a.SessionID
				q.put("evidence", t.ID, t.ProjectID, e)
				q.log("info", "task.review", t.ID, a.SessionID)
			} else if !a.ReadOnly {
				e.Author = a.SessionID
				q.put("evidence", t.ID, t.ProjectID, e)
			}
			return q.err
		}
		if s.SHA == "" || s.Worktree.SHA != s.SHA || s.Worktree.Branch == "" {
			return errors.New("worker did not return a verified worktree commit")
		}
		e = evidence{Author: a.SessionID}
		if s.Worktree.Base == s.SHA {
			if t.Kind != "analysis" && t.Workflow != "super-plan" && (t.Kind != "test" || len(p.Test) == 0) {
				return errors.New("no changed commit to verify; inspect the worktree and task request")
			}
			if (t.Kind != "test" || t.Workflow == "super-plan") && strings.TrimSpace(s.Result.Text) == "" {
				return errors.New("no plan or analysis was delivered")
			}
			e.Unchanged = true
			e.BaseSHA = s.SHA
		}
		if len(p.Test) > 0 {
			if !testPassed(s.Test, s.SHA, p.Test) {
				return errors.New("missing or stale build and test evidence")
			}
			e.TestSHA = s.SHA
			e.Test = s.Test
			q.log("info", "git.test", t.ID, s.SHA+" · "+s.Test.OutputSHA256)
		}
		if e.Unchanged {
			// Test and analysis requests may have no diff. No review is claimed and
			// no branch may be published for a verification of the base.
			for _, next := range children[planStep](q, "agent", t.ID) {
				if next.Mode == "review" && next.AttemptID == "" && next.Tries == 0 {
					q.remove("agent", next.ID)
					q.remove("session", next.SessionID)
					t.AgentCount--
				}
			}
			q.log("info", "git.no_change", t.ID, "Unchanged base "+s.SHA)
		} else {
			t.Commit = s.SHA
			t.Branch = s.Worktree.Branch
			q.log("info", "git.commit", t.ID, t.Commit)
		}
	case "review":
		if a.Role != "reviewer" || s.SHA != t.Commit || t.Commit == "" || a.SessionID == e.Author || e.Author == "" {
			return errors.New("independent review does not cover this commit")
		}
		if !approved(s.Result.Text, t.Commit) {
			return errors.New("independent reviewer did not approve this commit; inspect review transcript")
		}
		e.Reviewer = a.SessionID
		e.ReviewSHA = t.Commit
		q.log("info", "git.review", t.ID, t.Commit+" · "+a.SessionID)
	case "push":
		if s.SHA != t.Commit || s.SHA != e.TestSHA || s.SHA != e.ReviewSHA {
			return errors.New("publication evidence changed")
		}
		e.PushedSHA = s.SHA
		e.Next = time.Time{}
	case "regression":
		if !testPassed(s.Test, e.MergedSHA, p.Test) {
			return errors.New("post-merge regression did not pass")
		}
		e.Regression = s.Test
		// A build can outlast the GitHub observation which admitted it. Always
		// refresh the PR and head checks before allowing cleanup and dependants.
		e.NeedsCIRefresh = true
		e.Next = q.now
		q.log("info", "git.regression", t.ID, e.MergedSHA+" · "+s.Test.OutputSHA256)
	case "rollback":
		if !testPassed(s.Test, s.SHA, p.Test) {
			return errors.New("rollback tests did not pass")
		}
		e.Revert = s.Test
		t.Result = "Verified revert prepared locally on " + s.Worktree.Branch + " at " + s.SHA + ". Publish only after independent review."
		q.log("warn", "git.revert.prepared", t.ID, t.Result)
	}
	q.put("evidence", t.ID, t.ProjectID, e)
	return q.err
}
func testPassed(t *gitops.TestResult, sha string, argv []string) bool {
	return sha != "" && t != nil && t.SHA == sha && t.Passed && t.ExitCode == 0 && t.OutputSHA256 != "" && len(argv) > 0 && t.CommandSHA256 == instance.Digest(strings.Join(argv, "\x00"))
}
func (e evidence) ready(t Task, p Project) bool {
	return e.Author != "" && e.Reviewer != "" && e.Author != e.Reviewer && e.TestSHA == t.Commit && e.ReviewSHA == t.Commit && testPassed(e.Test, t.Commit, p.Test)
}
func (q *transaction) advance(t *Task, p Project) {
	q.progress(t)
	steps := children[planStep](q, "agent", t.ID)
	last := 0
	for _, a := range steps {
		last = max(last, a.Stage)
		if a.Status != Completed {
			return
		}
	}
	e, _ := get[evidence](q, "evidence", t.ID)
	if e.Unchanged && len(steps) > 0 && steps[len(steps)-1].Mode != "cleanup" {
		q.systemStep(t, "cleanup", last+1)
		return
	}
	if !p.AutoPR || t.Commit == "" {
		q.transition(t, Completed, "")
		return
	}
	if !e.ready(*t, p) {
		q.transition(t, Failed, "exact commit requires successful verification and independent review")
		return
	}
	switch {
	case e.Revert != nil:
		// A local revert never establishes that the shared base recovered.
		q.transition(t, Failed, "verified revert prepared locally; review and publish separately before starting dependent work")
	case e.PushedSHA == "":
		q.systemStep(t, "push", last+1)
	case e.MergedSHA == "":
		q.transition(t, Review, "awaiting GitHub checks and merge")
	case !testPassed(e.Regression, e.MergedSHA, p.Test):
		q.transition(t, Failed, "post-merge regression evidence missing")
	case len(steps) > 0 && steps[len(steps)-1].Mode == "regression":
		if e.NeedsCIRefresh {
			q.transition(t, Review, "regression passed, refreshing GitHub status before cleanup")
			return
		}
		pr := must[Pull](q, "pull", e.PullID)
		if !pr.Merged || pr.MergeSHA != e.MergedSHA || pr.SHA != t.Commit {
			q.transition(t, Failed, "post-merge pull request evidence changed")
			return
		}
		gate := gitops.Gate{SHA: t.Commit, RequiredChecks: p.RequiredChecks}
		if err := gate.CheckCI(pr.Pull); err != nil {
			q.transition(t, Review, "merged, awaiting CI before completion: "+err.Error())
			return
		}
		q.systemStep(t, "cleanup", last+1)
	default:
		q.transition(t, Completed, "")
	}
}
func (q *transaction) systemStep(t *Task, mode string, stage int) {
	q.step(t, routing.Step{Role: mode, Stage: stage}, mode)
	q.transition(t, Queued, mode)
}
func (q *transaction) rollback(t *Task) error {
	if err := q.checkPolicy(*t, must[Project](q, "project", t.ProjectID)); err != nil {
		return err
	}
	e := must[evidence](q, "evidence", t.ID)
	if e.MergedSHA == "" || !terminal(t.Status) && t.Status != Review || len(children[attempt](q, "active", t.ID)) != 0 {
		return conflict("rollback requires a confirmed merge and idle worker")
	}
	steps := children[planStep](q, "agent", t.ID)
	for _, a := range steps {
		if a.Mode == "rollback" {
			return conflict("rollback already requested")
		}
		if a.Status != Completed {
			// Keep failed regression evidence and move it out of the active graph.
			q.put("archived_step", a.ID, t.ID, a)
			q.remove("agent", a.ID)
		}
	}
	q.systemStep(t, "rollback", len(steps)+1)
	return q.err
}

// A merge is an external write. Mark the intent before sending, and on a
// restart reconcile via GitHub before any subsequent action.
func (h *Hub) syncPull(ctx context.Context, taskID string) error {
	var t Task
	var p Project
	var e evidence
	var pr Pull
	if err := h.run(ctx, func(q *transaction) error {
		t = must[Task](q, "task", taskID)
		if t.Status != Review {
			return nil
		}
		e = must[evidence](q, "evidence", taskID)
		p = must[Project](q, "project", t.ProjectID)
		if err := q.checkPolicy(t, p); err != nil {
			return err
		}
		if !e.ready(t, p) || e.PushedSHA != t.Commit {
			return conflict("publication evidence invalidated")
		}
		if e.PullID != "" {
			pr = must[Pull](q, "pull", e.PullID)
		} else {
			// EnsurePR reconciles by branch before a write, even after a crash.
			// Do not accept a competing cancellation until this request settles.
			e.Publishing = true
			q.put("evidence", t.ID, t.ProjectID, e)
		}
		return q.err
	}); err != nil || t.Status != Review {
		return err
	}
	var live gitops.Pull
	var err error
	gate := gitops.Gate{Enabled: p.AutoMerge, Base: p.Base, Branch: t.Branch, SHA: t.Commit, TestSHA: e.TestSHA, ReviewSHA: e.ReviewSHA, Author: e.Author, Reviewer: e.Reviewer, RequiredChecks: p.RequiredChecks}
	gate.ExpectedMerge = e.MergeReceiptSHA
	if gate.ExpectedMerge == "" {
		gate.ExpectedMerge = e.MergedSHA
	}
	if pr.Number == 0 {
		live, err = h.github.EnsurePR(ctx, p.Repo, p.Base, t.Branch, t.Commit, "CatDori task "+t.ID, "Automated submission. Independent review and configured tests cover commit "+t.Commit+".")
	} else {
		live, err = h.github.StatusFor(ctx, p.Repo, pr.Number, &gate)
	}
	if err != nil {
		return h.deferPull(ctx, t.ID, err)
	}
	merge := false
	err = h.run(ctx, func(q *transaction) error {
		current := must[Task](q, "task", taskID)
		if current.Status != Review || current.Commit != t.Commit {
			return nil
		}
		e = must[evidence](q, "evidence", taskID)
		e.Publishing = false
		if e.PullID == "" {
			e.PullID = id()
		}
		pr = Pull{ID: e.PullID, TaskID: t.ID, Repo: p.Repo, Pull: live, UpdatedAt: stamp(q.now)}
		q.put("pull", pr.ID, t.ID, pr)
		e.Next = q.now.Add(90 * time.Second)
		e.Retries = 0
		if live.SHA != t.Commit || live.Branch != t.Branch || live.Base != p.Base {
			q.invalidatePull(&current, &e)
		} else if live.Merged && live.MergeSHA != "" {
			e.Merging = false
			if e.MergeReceiptSHA != "" && e.MergeReceiptSHA != live.MergeSHA {
				e.Uncertain = true
				q.transition(&current, Failed, "GitHub merge SHA contradicts the confirmed merge receipt, inspect GitHub")
			} else if e.MergedSHA == "" {
				e.MergedSHA = live.MergeSHA
				q.log("info", "git.merged", t.ID, live.MergeSHA)
				q.systemStep(&current, "regression", len(children[planStep](q, "agent", t.ID))+1)
			} else if e.MergedSHA != live.MergeSHA {
				q.transition(&current, Failed, "merge identity changed; inspect GitHub")
			} else {
				// Required CI may settle after an external merge. Preserve the
				// completed regression and never enqueue a second merge.
				e.NeedsCIRefresh = false
				q.put("evidence", t.ID, t.ProjectID, e)
				q.advance(&current, p)
			}
		} else if live.State == "closed" {
			e.Merging = false
			q.transition(&current, Failed, "PR closed without a merge")
		} else if e.Merging {
			// A failed HTTP response can hide a successful write. Do not replay it.
			e.Merging = false
			e.Uncertain = true
			q.transition(&current, Review, "merge result uncertain; automatic writes suspended, check GitHub")
		} else if !e.Uncertain && gate.Check(live) == nil {
			merge = true
		} else if !e.Uncertain {
			reason := "awaiting manual merge"
			if p.AutoMerge {
				if block := gate.Check(live); block != nil {
					reason = block.Error()
				}
			}
			if current.Reason != reason {
				q.transition(&current, Review, reason)
			}
		}
		q.put("evidence", t.ID, t.ProjectID, e)
		return q.err
	})
	if err != nil || !merge {
		return err
	}
	_, err = h.github.MergeWithIntent(ctx, p.Repo, live.Number, gate, func() error {
		return h.run(ctx, func(q *transaction) error {
			current := must[Task](q, "task", taskID)
			proj := must[Project](q, "project", t.ProjectID)
			confirmed := must[evidence](q, "evidence", taskID)
			if current.Status != Review || current.Commit != t.Commit || current.Branch != t.Branch || !proj.AutoMerge ||
				!confirmed.ready(current, proj) || confirmed.PushedSHA != t.Commit || confirmed.PullID != e.PullID ||
				confirmed.Merging || confirmed.Uncertain || confirmed.MergedSHA != "" {
				return conflict("pull request no longer authorized")
			}
			if err := q.checkPolicy(current, proj); err != nil {
				return err
			}
			confirmed.Merging = true
			q.put("evidence", taskID, t.ProjectID, confirmed)
			q.log("info", "git.merge.request", taskID, t.Commit)
			return q.err
		})
	}, func(sha string) error {
		// The external write has already completed. Persist its response
		// even if the poll timeout expires while reading the last bytes.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return h.run(saveCtx, func(q *transaction) error {
			e := must[evidence](q, "evidence", taskID)
			if sha == "" || !e.Merging || e.PullID != pr.ID || e.PushedSHA != t.Commit {
				return errors.New("unconfirmed merge outcome")
			}
			e.MergeReceiptSHA = sha
			e.Next = q.now
			q.put("evidence", t.ID, t.ProjectID, e)
			q.log("info", "git.merge.receipt", taskID, sha)
			return q.err
		})
	})
	if err != nil {
		return h.deferPull(ctx, t.ID, err)
	}
	return nil
}

func (q *transaction) invalidatePull(t *Task, e *evidence) {
	e.TestSHA, e.ReviewSHA = "", ""
	e.Uncertain = e.Uncertain || e.Merging
	e.Merging = false
	reason := "PR revision changed. Submit a new task for verification."
	if e.Uncertain {
		reason = "PR revision changed after a merge request. Check the merge outcome on GitHub before starting a new task."
	}
	q.transition(t, Failed, reason)
}

func (h *Hub) deferPull(ctx context.Context, taskID string, problem error) error {
	return h.run(ctx, func(q *transaction) error {
		t := must[Task](q, "task", taskID)
		if t.Status != Review {
			return nil
		}
		e := must[evidence](q, "evidence", taskID)
		e.Publishing = false
		if errors.Is(problem, gitops.ErrMergeConflict) {
			e.Merging = false
			e.Uncertain = true
			q.transition(&t, Failed, gitops.ErrMergeConflict.Error())
			q.put("evidence", t.ID, t.ProjectID, e)
			return q.err
		}
		if errors.Is(problem, gitops.ErrRevisionChanged) {
			q.invalidatePull(&t, &e)
			q.put("evidence", t.ID, t.ProjectID, e)
			return q.err
		}
		delay := time.Minute << min(e.Retries, 6)
		var api *gitops.APIError
		if errors.As(problem, &api) {
			delay = max(delay, api.RetryAfter)
		}
		e.Next = q.now.Add(delay)
		e.Retries++
		q.put("evidence", t.ID, t.ProjectID, e)
		q.log("warn", "github.backoff", taskID, fmt.Sprintf("retry in %s: %s", delay, short(redact.Text(problem.Error()), 512)))
		return q.err
	})
}
