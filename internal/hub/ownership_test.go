package hub

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// A worker disconnected after committing some usage. The Hub is restarted
// with a second eligible worker before the receipt arrives. No new inference
// or second reservation may appear for either task.
func TestReviewOwnerAndPartialMeterAcrossRestart(t *testing.T) {
	h, now := reviewClock(t)
	p := h.submit(t, "projects", Project{Name: "moving", Path: t.TempDir(), Paths: map[string]string{"second": "project"}}).(Project)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 0.5}))
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Summarise", Kind: "question", EstimateUSD: 0.5}).(Task)
	r := h.take(t)[0]
	first := omp.Usage{Input: 3, Output: 1, Total: 4, CostUSD: 0.25, CostKnown: true}
	h.test(t, func(q *transaction) {
		check(t, q.receipt(r, worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Running, Stage: "omp", Cursor: 1,
			Events: []worker.Event{{Seq: 1, Time: q.now, Event: omp.Event{Kind: "usage", Usage: &first, Model: "fixture/one"}}}}, true))
	})
	check(t, h.Close())
	h2, err := New(t.Context(), h.home, h.config)
	check(t, err)
	defer h2.Close()
	h2.clock = func() time.Time { return *now }
	h2.online(t)
	h2.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.ID, n.Name, n.Host, n.Root, n.Identity, n.Weight = "second", "second", "second-fixture", "/fixture", "alternate", 10
		q.put("worker", n.ID, "", n)
	})
	h2.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Another request", Kind: "question", EstimateUSD: 0.25})
	calls := 0
	h2.transport.start = func(context.Context, worker.Target, worker.Job) (worker.Snapshot, error) {
		t.Fatal("replayed Start rather than polling the original worker")
		return worker.Snapshot{}, nil
	}
	h2.transport.poll = func(_ context.Context, w worker.Target, key string, cursor int64) (worker.Snapshot, error) {
		calls++
		if w.Identity != r.Target.Identity || key != r.ID || cursor != 1 {
			t.Fatalf("poll was redirected, identity=%s cursor=%d", w.Identity, cursor)
		}
		if calls == 1 {
			return worker.Snapshot{}, errors.New("worker unavailable")
		}
		return worker.Snapshot{ID: r.ID, Identity: w.Identity, Cursor: 1, Stage: "finalize", State: worker.Succeeded,
			Result: omp.Result{Text: "Done", Usage: omp.Usage{Input: 6, Output: 2, Total: 8, CostKnown: true, CostUSD: 0.5}, State: omp.State{Model: "fixture/one"}}}, nil
	}
	check(t, h2.reconcile(t.Context(), r.ID))
	if runs := h2.take(t); len(runs) != 1 || runs[0].ID != r.ID || runs[0].WorkerID != r.WorkerID || runs[0].Budget != 0.25 {
		t.Fatalf("invalid interim reservations: %+v", runs)
	}
	*now = now.Add(2 * time.Second)
	check(t, h2.reconcile(t.Context(), r.ID))
	check(t, h2.reconcile(t.Context(), r.ID))
	if runs := h2.take(t); len(runs) != 0 {
		t.Fatal("additional admission beyond daily budget")
	}
	v := h2.view(t)
	var settled Task
	for _, x := range v.Tasks {
		if x.ID == task.ID {
			settled = x
		}
	}
	var tokens int64
	for _, x := range v.Usage {
		if x.WorkerID != r.WorkerID || x.AttemptID != r.ID {
			t.Fatal("meter attribution changed")
		}
		tokens += x.Total
	}
	t.Logf("polls=%d attempts=%d settled=%s cost=%.2f usage rows=%d tokens=%d", calls, settled.Attempts, settled.Status, settled.Cost, len(v.Usage), tokens)
	if calls != 2 || settled.Status != Completed || settled.Attempts != 1 || settled.Cost != 0.5 || !settled.CostKnown || tokens != 8 || len(v.Usage) != 2 {
		t.Fatal("unexpected accounting or duplicate attempt after restart")
	}
}
