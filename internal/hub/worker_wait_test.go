package hub

import (
	"slices"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

func TestWorkerSlotWaitAndAutomaticDispatch(t *testing.T) {
	h, now := reviewClock(t)
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Analyze", Kind: "analysis", AgentCount: 3})
	if runs := h.take(t); len(runs) != 2 {
		t.Fatal("expected two simultaneous analysts")
	}
	waiting := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Question?", Kind: "question"}).(Task)
	runs := h.take(t)
	before := h.view(t)
	blocked := before.Tasks[0]
	if len(runs) != 2 || blocked.ID != waiting.ID || blocked.Status != Blocked || blocked.Reason != "waiting for a free worker slot" {
		t.Fatalf("unexpected admission or reason: %d active, task %+v", len(runs), blocked)
	}
	*now = now.Add(time.Second)
	h.take(t)
	after := h.view(t)
	if after.Tasks[0].UpdatedAt != blocked.UpdatedAt || len(after.Logs) != len(before.Logs) {
		t.Fatal("a repeated wait produced another transition")
	}
	h.finish(t, runs[0])
	runs = h.take(t)
	if len(runs) != 2 || !slices.ContainsFunc(runs, func(r attempt) bool { return r.TaskID == waiting.ID }) {
		t.Fatal("queued task did not start when a slot became free")
	}
	if got := h.view(t).Tasks[0]; got.Status != Running || got.Reason != "" {
		t.Fatal("slot reason survived admission", got)
	}
}

func TestWorkerWaitReasons(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*node)
		reason string
	}{
		{"offline", func(n *node) { n.Status = "offline" }, "waiting for an online worker"},
		{"stale", func(n *node) { n.UpdatedAt = stamp(parse(n.UpdatedAt).Add(-time.Minute)) }, "waiting for an online worker"},
		{"project access", func(n *node) { n.Projects = []string{"other"} }, "waiting for a worker with project access"},
		{"discovery", func(n *node) { n.Error = "private diagnostic" }, "waiting for OMP on a worker"},
		{"selected model", func(n *node) { n.Caps.DefaultModel = "provider/other" }, "waiting for a worker with the selected models"},
		{"tools", func(n *node) { n.Caps.Tools = nil }, "waiting for a worker with the required workflow tools"},
		{"reported slots", func(n *node) { n.Active = n.Slots }, "waiting for a free worker slot"},
		{"low memory", func(n *node) { n.AvailableMB = 100 }, "waiting for worker resources"},
		{"unknown disk", func(n *node) { n.FreeMB = 0 }, "waiting for worker resources"},
		{"cpu pressure", func(n *node) { n.CPU = 99 }, "waiting for worker resources"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := reviewClock(t)
			p := h.project(t)
			h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Edit", Kind: "edit", Model: "provider/selected", Workflow: "orchestrate"})
			h.test(t, func(q *transaction) {
				n := must[node](q, "worker", "local")
				tc.change(&n)
				q.put("worker", n.ID, "", n)
			})
			if runs := h.take(t); len(runs) != 0 {
				t.Fatal("ineligible worker dispatched")
			}
			if got := h.view(t).Tasks[0]; got.Status != Blocked || got.Reason != tc.reason {
				t.Fatalf("got status %q and reason %q, want blocked and %q", got.Status, got.Reason, tc.reason)
			}
		})
	}
}

func TestWorkerWaitPrefersClosestMatch(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.submit(t, "projects", Project{Name: "worktree", Path: t.TempDir(), Worktree: true}).(Project)
	reviewPolicy(t, h, map[string]routing.Role{"reviewer": {Model: "test/reviewer"}})
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Edit", Kind: "edit"}).(Task)
	h.test(t, func(q *transaction) {
		busy := must[node](q, "worker", "local")
		busy.Active = busy.Slots
		missing := busy
		missing.ID, missing.Identity = "other", "other-id"
		missing.Active = 0
		missing.Caps.Models = []omp.Model{{Provider: "test", ID: "writer"}}
		workers := []node{busy, missing}
		for range 2 {
			h.dispatch(q, workers)
			if got := must[Task](q, "task", task.ID); got.Reason != "waiting for a free worker slot" {
				t.Fatal("a worker lacking the review model hid the slot wait", got)
			}
			slices.Reverse(workers)
		}
		busy.Status = "offline"
		h.dispatch(q, []node{busy, missing})
		got := must[Task](q, "task", task.ID)
		if got.Reason != "waiting for a worker with the selected models" {
			t.Fatal("a writer must have access to the required review model", got)
		}
		got.WorkerID = busy.ID
		q.put("task", task.ID, p.ID, got)
		// Even an idle worker with the right models cannot replace the owner.
		missing.Caps.Models = append(missing.Caps.Models, omp.Model{Provider: "test", ID: "reviewer"})
		h.dispatch(q, []node{busy, missing})
		if got = must[Task](q, "task", task.ID); got.Reason != "waiting for the original worker" {
			t.Fatal("a pinned task must wait for its original worker", got)
		}
		busy.Status, missing.AvailableMB = "online", 100
		got.WorkerID = ""
		q.put("task", task.ID, p.ID, got)
		h.dispatch(q, []node{busy, missing})
		if got = must[Task](q, "task", task.ID); got.Reason != "waiting for worker resources" {
			t.Fatal("one eligible worker has a free slot but not enough memory", got)
		}
	})
}

func TestHubWideCapacity(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"max_agents": 1}))
	input := Input{ProjectID: p.ID, Prompt: "Explain the entry point", Kind: "question"}
	h.submit(t, "tasks", input)
	first := h.take(t)[0]
	pending := h.submit(t, "tasks", input).(Task)
	runs := h.take(t)
	got := h.view(t)
	if len(runs) != 1 || runs[0].ID != first.ID || got.Tasks[0].ID != pending.ID || got.Tasks[0].Status != Queued ||
		got.ActiveAttempts != 1 || got.Settings.MaxAgents != 1 || got.Workers[0].Slots <= 1 {
		t.Fatalf("hub admission was confused with worker capacity: %d active, %d slots", got.ActiveAttempts, got.Workers[0].Slots)
	}
	h.finish(t, first)
	h.test(t, func(q *transaction) {
		w := must[node](q, "worker", "local")
		w.Active = 1
		q.put("worker", w.ID, "", w)
	})
	if got := h.view(t); got.ActiveAttempts != 0 || got.Workers[0].Active != 1 {
		t.Fatal("a stale worker probe inflated the hub reservation count")
	}
	if runs := h.take(t); len(runs) != 1 || runs[0].TaskID != pending.ID {
		t.Fatal("pending job did not start after hub capacity became available")
	}
}
