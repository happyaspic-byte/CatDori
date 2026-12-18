package hub

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func setupSplitReview(t *testing.T) (*Hub, Task, gitops.Worktree) {
	t.Helper()
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "large", Path: t.TempDir(), Worktree: true, Base: "main", AutoPR: true, Repo: "example/test", Test: []string{"make", "check"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "Update both components."}).(Task)
	tree := gitops.Worktree{Base: strings.Repeat("1", 40), SHA: strings.Repeat("2", 40), Branch: "catdori/" + task.ID}
	h.job(t, "run", worker.Snapshot{SHA: tree.SHA, Worktree: tree, Test: proof(tree.SHA), Result: omp.Result{Text: "private-writer-report"}})
	return h, task, tree
}

func TestPartialReviewCannotAuthorizePush(t *testing.T) {
	h, task, tree := setupSplitReview(t)
	s := splitVerdict(tree, 1)
	s.Result.Text = "CATDORI_APPROVE " + tree.SHA
	h.job(t, "review", s)
	if task := h.view(t).Tasks[0]; task.Status != Failed {
		t.Fatalf("partial review accepted a whole-commit verdict: %s", task.Status)
	}
	h.test(t, func(q *transaction) {
		if e := must[evidence](q, "evidence", task.ID); e.ReviewSHA != "" || e.Reviewer != "" {
			t.Fatal("premature review evidence")
		}
	})
	if len(h.take(t)) != 0 {
		t.Fatal("premature job after partial verdict")
	}
}

func splitVerdict(tree gitops.Worktree, number int) worker.Snapshot {
	part := &worker.ReviewPart{Number: number, Parts: 2, Bytes: 130000, Digest: strings.Repeat("a", 64)}
	text := "CATDORI_APPROVE " + tree.SHA
	if number <= part.Parts {
		text = "section-observation\n" + part.PartVerdict(tree.SHA)
	}
	return worker.Snapshot{SHA: tree.SHA, Worktree: tree, ReviewPart: part, Result: omp.Result{Text: text}}
}

func TestSplitReviewPublication(t *testing.T) {
	h, task, tree := setupSplitReview(t)
	sessions := make(map[string]bool)
	for number := 1; number <= 3; number++ {
		want := splitVerdict(tree, number)
		runs := h.take(t)
		if len(runs) != 1 {
			t.Fatalf("part %d: %d jobs", number, len(runs))
		}
		r := runs[0]
		j := r.Job
		if j.Mode != "review" || j.SHA != tree.SHA || !j.ReadOnly || j.AutoApprove || j.RequireHistory ||
			j.Session == "" || sessions[j.Session] || j.ReviewPart == nil || strings.Contains(j.Prompt, "private-writer-report") {
			t.Fatalf("unexpected assignment for part %d", number)
		}
		sessions[j.Session] = true
		if number == 1 && *j.ReviewPart != (worker.ReviewPart{}) || number > 1 && *j.ReviewPart != *want.ReviewPart {
			t.Fatal("wrong cursor", j.ReviewPart)
		}
		if final := number == 3; final != (strings.Count(j.Prompt, "section-observation") == 2) {
			t.Fatal("expected bounded part notes only in the final review")
		}
		h.job(t, "review", want)
		// Transport replays do not count as a second approval.
		check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, want, true) }))
		h.test(t, func(q *transaction) {
			e := must[evidence](q, "evidence", task.ID)
			current := must[Task](q, "task", task.ID)
			progress := current.ReviewProgress
			if progress == nil || progress.Parts != 2 || progress.Bytes != 130000 || progress.Approved != min(number, 2) || progress.Complete != (number == 3) ||
				e.TestSHA != tree.SHA || e.BaseSHA != tree.Base || (e.ReviewSHA == tree.SHA) != (number == 3) ||
				(e.Reviewer == j.Session) != (number == 3) || e.PushedSHA != "" {
				t.Fatalf("premature or missing verification at %d: %+v", number, progress)
			}
			session := must[Session](q, "session", j.Session)
			if session.Status != Completed || session.ReviewPart == nil || *session.ReviewPart != *want.ReviewPart {
				t.Fatal("historical session no longer identifies its part")
			}
			receipt := must[attempt](q, "receipt", r.ID)
			if receipt.ReviewPart == nil || *receipt.ReviewPart != *want.ReviewPart || receipt.Job.Prompt != "" {
				t.Fatal("review metadata missing or prompt retained")
			}
		})
	}
	if runs := h.take(t); len(runs) != 1 || runs[0].Job.Mode != "push" || runs[0].Job.SHA != tree.SHA {
		t.Fatal("exact commit never reached publication")
	}
}

func TestSplitReviewInvalidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*worker.Snapshot)
	}{
		{"missing plan", func(s *worker.Snapshot) { s.ReviewPart = nil; s.Result.Text = "CATDORI_APPROVE " + s.SHA }},
		{"skipped part", func(s *worker.Snapshot) { s.ReviewPart.Number++; s.Result.Text = "CATDORI_APPROVE " + s.SHA }},
		{"replayed part", func(s *worker.Snapshot) { s.ReviewPart.Number--; s.Result.Text = s.ReviewPart.PartVerdict(s.SHA) }},
		{"different digest", func(s *worker.Snapshot) {
			s.ReviewPart.Digest = strings.Repeat("b", 64)
			s.Result.Text = s.ReviewPart.PartVerdict(s.SHA)
		}},
		{"different count", func(s *worker.Snapshot) { s.ReviewPart.Parts++; s.Result.Text = s.ReviewPart.PartVerdict(s.SHA) }},
		{"changed size", func(s *worker.Snapshot) { s.ReviewPart.Bytes++ }},
		{"different base", func(s *worker.Snapshot) { s.Worktree.Base = strings.Repeat("3", 40) }},
		{"different branch", func(s *worker.Snapshot) { s.Worktree.Branch = "main" }},
		{"different head", func(s *worker.Snapshot) { s.Worktree.SHA = strings.Repeat("3", 40) }},
		{"different commit", func(s *worker.Snapshot) {
			s.SHA = strings.Repeat("3", 40)
			s.Result.Text = s.ReviewPart.PartVerdict(s.SHA)
		}},
		{"rejected", func(s *worker.Snapshot) { s.Result.Text += "\nCATDORI_REJECT" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, task, tree := setupSplitReview(t)
			h.job(t, "review", splitVerdict(tree, 1))
			invalid := splitVerdict(tree, 2)
			tc.change(&invalid)
			h.job(t, "review", invalid)
			if got := h.view(t).Tasks[0]; got.Status != Failed || got.ReviewProgress == nil || got.ReviewProgress.Approved != 1 || len(h.take(t)) != 0 {
				t.Fatal("invalid second verdict accepted", got)
			}
			check(t, h.change(t, "POST", "tasks", task.ID, "retry", nil))
			runs := h.take(t)
			if len(runs) != 1 || runs[0].Job.ReviewPart == nil || *runs[0].Job.ReviewPart != *splitVerdict(tree, 2).ReviewPart {
				t.Fatal("explicit retry lost the first unapproved part")
			}
		})
	}
}

func TestSplitReviewControlRace(t *testing.T) {
	for _, action := range []string{"pause", "cancel"} {
		for _, verdict := range []string{"approve", "reject"} {
			t.Run(action+"/"+verdict, func(t *testing.T) {
				h, task, tree := setupSplitReview(t)
				r := h.take(t)[0]
				check(t, h.change(t, "POST", "tasks", task.ID, action, nil))
				s := splitVerdict(tree, 1)
				approved := 1
				if verdict == "reject" {
					s.Result.Text = "CATDORI_REJECT"
					approved = 0
				}
				s.ID, s.Identity, s.State = r.ID, r.Target.Identity, worker.Succeeded
				check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
				want, next := Paused, "resume"
				if action == "cancel" {
					want, next = Canceled, "retry"
				}
				got := h.view(t).Tasks[0]
				if got.Status != want || got.ReviewProgress == nil || got.ReviewProgress.Approved != approved || len(h.take(t)) != 0 {
					t.Fatalf("lost review state after %s: status=%s progress=%+v", action, got.Status, got.ReviewProgress)
				}
				check(t, h.change(t, "POST", "tasks", task.ID, next, nil))
				run := h.take(t)[0]
				if run.Job.ReviewPart == nil || run.Job.ReviewPart.Number != approved+1 ||
					(run.Job.Session == r.Job.Session) != (approved == 0) || run.Job.RequireHistory != (approved == 0) {
					t.Fatal("incorrect review session or cursor after operator action")
				}
			})
		}
	}
}

func TestSplitReviewBudget(t *testing.T) {
	h, _, tree := setupSplitReview(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 0.5, "monthly_budget": 2}))
	s := splitVerdict(tree, 1)
	s.Cursor = 1
	s.Events = []worker.Event{{Seq: 1, Time: h.clock(), Event: omp.Event{Kind: "usage", Model: "test/first", Usage: &omp.Usage{Total: 10, CostUSD: 0.5, CostKnown: true}}}}
	h.job(t, "review", s)
	if runs := h.take(t); len(runs) != 0 || h.view(t).Tasks[0].Reason != "budget limit or active cost reservations" {
		t.Fatalf("second part escaped the budget: %d runs, reason %q", len(runs), h.view(t).Tasks[0].Reason)
	}
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 1, "monthly_budget": 2}))
	if runs := h.take(t); len(runs) != 1 || runs[0].Job.TurnBudget != 0.5 || runs[0].Job.ReviewPart == nil || runs[0].Job.ReviewPart.Number != 2 {
		t.Fatal("second part lost its budget reservation or position")
	}
}

func TestSplitReviewRejectsMissingTerminalMetadata(t *testing.T) {
	h, task, tree := setupSplitReview(t)
	r := h.take(t)[0]
	part := splitVerdict(tree, 1)
	raw, err := json.Marshal(part.ReviewPart)
	check(t, err)
	s := worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Running, Cursor: 1, Events: []worker.Event{{Seq: 1, Time: h.clock(), Event: omp.Event{Kind: "review_part", Text: string(raw)}}}}
	check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
	got := h.view(t).Tasks[0].ReviewProgress
	if got == nil || got.Approved != 0 || got.Complete {
		t.Fatal("announcement must only initialize review progress")
	}
	s.State, s.SHA, s.Worktree, s.Events = worker.Succeeded, tree.SHA, tree, nil
	s.Result.Text = "CATDORI_APPROVE " + tree.SHA
	r.Cursor = 1
	check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
	if got := h.view(t).Tasks[0]; got.Status != Failed || got.ID != task.ID {
		t.Fatal("missing terminal part receipt allowed publication")
	}
}

func TestSplitReviewPreservesRequestedPlan(t *testing.T) {
	h, task, tree := setupSplitReview(t)
	h.job(t, "review", splitVerdict(tree, 1))
	r := h.take(t)[0]
	if r.Job.ReviewPart == nil || r.Job.ReviewPart.Number != 2 {
		t.Fatal("missing second assignment")
	}
	// The completed request carries the expected plan. A stale task record
	// cannot downgrade that request to a single-turn approval.
	h.test(t, func(q *transaction) {
		current := must[Task](q, "task", task.ID)
		current.ReviewProgress = nil
		q.put("task", current.ID, current.ProjectID, current)
	})
	h.job(t, "review", worker.Snapshot{SHA: tree.SHA, Worktree: tree, Result: omp.Result{Text: "CATDORI_APPROVE " + tree.SHA}})
	if got := h.view(t).Tasks[0]; got.Status != Failed || len(h.take(t)) != 0 {
		t.Fatal("split assignment downgraded to a single approval")
	}
}

func TestReviewRejectsDifferentCheckout(t *testing.T) {
	h, _, tree := setupSplitReview(t)
	tree.Base = strings.Repeat("a", 40)
	h.job(t, "review", worker.Snapshot{SHA: tree.SHA, Worktree: tree, Result: omp.Result{Text: "CATDORI_APPROVE " + tree.SHA}})
	if got := h.view(t).Tasks[0]; got.Status != Failed || len(h.take(t)) != 0 {
		t.Fatal("wrong starting revision accepted")
	}
}

func TestSplitReviewWorkerUpgrade(t *testing.T) {
	h := newTestHub(t)
	remote := h.submit(t, "workers", map[string]string{"name": "builder", "host": "builder", "root": "/work"}).(Worker)
	p := h.submit(t, "projects", Project{Name: "remote", Path: "relative", Worktree: true, Base: "main"}).(Project)
	info := worker.HostInfo{Identity: "builder-test", CPUs: 8, CPU: 1, RAMMB: 16384, FreeMB: 12000, DiskFreeMB: 25000, Tools: map[string]string{"git": "git"}}
	h.transport.probe = func(context.Context, worker.Target) (worker.HostInfo, error) { return info, nil }
	h.transport.inspect = func(context.Context, worker.Target, string) (omp.Capabilities, error) {
		return omp.Capabilities{Tools: []string{"task", "eval"}, Version: omp.TestedVersion}, nil
	}
	h.inspections = make(chan struct{}, 1)
	probe := func() {
		t.Helper()
		var n node
		h.test(t, func(q *transaction) { n = must[node](q, "worker", remote.ID) })
		check(t, h.probe(t.Context(), n))
		h.test(t, func(q *transaction) {
			w := must[node](q, "worker", remote.ID)
			if slices.Contains(w.Tools, worker.ReviewCapability) || !slices.Contains(w.Tools, "git") {
				t.Fatal("wire capability appeared as a tool")
			}
		})
	}
	probe()
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "Update both components."}).(Task)
	tree := gitops.Worktree{Base: strings.Repeat("1", 40), SHA: strings.Repeat("2", 40), Branch: "catdori/" + task.ID}
	h.job(t, "run", worker.Snapshot{SHA: tree.SHA, Worktree: tree, Result: omp.Result{Text: "writer"}})
	if runs := h.take(t); len(runs) != 1 || runs[0].Job.ReviewPart != nil || !strings.Contains(runs[0].Job.Prompt, "CATDORI_APPROVE "+tree.SHA) {
		t.Fatal("old SSH worker received an incompatible review request")
	}
	h.job(t, "review", worker.Snapshot{State: worker.Failed, Error: "review diff exceeds 96 KiB; split the task or review manually"})
	info.Tools[worker.ReviewCapability] = "1"
	probe()
	check(t, h.change(t, "POST", "tasks", task.ID, "retry", nil))
	h.job(t, "review", splitVerdict(tree, 1))
	delete(info.Tools, worker.ReviewCapability)
	probe()
	if len(h.take(t)) != 0 || h.view(t).Tasks[0].Reason != "waiting for the original worker to support split reviews" {
		t.Fatal("mixed versions downgraded an incomplete plan")
	}
	info.Tools[worker.ReviewCapability] = "1"
	probe()
	if runs := h.take(t); len(runs) != 1 || runs[0].WorkerID != remote.ID || runs[0].Job.ReviewPart == nil || runs[0].Job.ReviewPart.Number != 2 {
		t.Fatal("worker upgrade did not restore the pending review part")
	}
}
