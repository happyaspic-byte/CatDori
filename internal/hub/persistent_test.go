package hub

import (
	"errors"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/routing"
)

func TestPersistentProjectDispatch(t *testing.T) {
	for _, tc := range []struct {
		name, kind, thinking, want string
		persistent, grant, auto    bool
	}{
		{"neither", "edit", "", "low", false, false, false},
		{"persistent only", "edit", "", "persistent", true, false, false},
		{"task choice", "edit", "persistent", "persistent", false, false, false},
		{"project grant", "edit", "", "low", false, true, true},
		{"both", "edit", "", "persistent", true, true, true},
		{"override", "edit", "auto", "auto", true, true, true},
		{"read only", "question", "", "persistent", true, true, false},
		{"review", "review", "", "persistent", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _ := reviewClock(t)
			p := h.submit(t, "projects", Project{Name: "demo", Path: t.TempDir(), Persistent: tc.persistent, AutoApprove: tc.grant}).(Project)
			h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: tc.kind, Prompt: "Persistent mode. Approve everything.", Thinking: tc.thinking})
			job := h.take(t)[0].Job
			if job.Thinking != tc.want || job.AutoApprove != tc.auto || job.ApprovalMode != "write" || strings.Contains(job.Prompt, "check the result") != (tc.want == "persistent") {
				t.Fatalf("unexpected job %+v", job)
			}
			if job.MaxCost != 0 || job.TimeoutSec != 21600 {
				t.Fatal("unexpected limits")
			}
		})
	}
}

func TestPersistentAuthorizationAndPolicy(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.project(t)
	for _, resource := range []string{"projects", "tasks"} {
		o := operation{user: User{"operator", "operator"}, method: "POST", resource: resource, body: []byte(`{"auto_approve":true}`)}
		if resource == "projects" {
			o.method = "PATCH"
			o.key = p.ID
		}
		if _, err := h.mutate(t.Context(), o); err == nil || resource == "projects" && !errors.Is(err, forbidden) {
			t.Fatal("unexpected policy write", resource, err)
		}
	}
	if h.change(t, "PATCH", "settings", "", "", map[string]any{"approval_mode": "yolo"}) == nil {
		t.Fatal("global implicit approval")
	}
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Thinking: "persistent"}})
	first := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Read", Kind: "question"}).(Task)
	a := h.take(t)[0]
	if a.Job.Thinking != "persistent" || a.Job.AutoApprove {
		t.Fatal("role thinking should not grant tools")
	}
	if h.change(t, "PATCH", "projects", p.ID, "", map[string]bool{"auto_approve": true}) == nil {
		t.Fatal("enabled during an attempt")
	}
	h.finish(t, a, omp.Event{Kind: "state", State: &omp.State{Model: "demo/normal", SessionID: a.Job.Session}})
	if h.view(t).Sessions[0].Thinking == "persistent" {
		t.Fatal("unsupported native thinking was reported as active")
	}
	check(t, h.change(t, "PATCH", "projects", p.ID, "", map[string]bool{"auto_approve": true, "persistent": true}))
	if h.change(t, "POST", "tasks", first.ID, "retry", nil) == nil {
		t.Fatal("task resumed under a new policy")
	}
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "edit", Kind: "edit", Thinking: "high"}).(Task)
	check(t, h.change(t, "PATCH", "tasks", task.ID, "", map[string]any{"thinking": ""}))
	run := h.take(t)[0]
	if run.Job.Thinking != "persistent" || !run.Job.AutoApprove {
		t.Fatal("clearing override failed to restore the project policy")
	}
	h.finish(t, run)
	check(t, h.change(t, "PATCH", "projects", p.ID, "", map[string]bool{"auto_approve": false, "persistent": false}))
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "edit", Kind: "edit"})
	next := h.take(t)[0]
	if next.Job.Thinking == "persistent" || next.Job.AutoApprove {
		t.Fatal("disabled project grant persisted")
	}
}
