package hub

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func reviewClock(t *testing.T) (*Hub, *time.Time) {
	h := newTestHub(t)
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	h.clock = func() time.Time { return now }
	h.online(t)
	return h, &now
}
func reviewPolicy(t *testing.T, h *Hub, roles map[string]routing.Role) {
	t.Helper()
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"roles": roles}))
}

func TestRuntimeReviewRoleOverride(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.project(t)
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "test/pinned", Thinking: "medium", Failover: []string{"test/fallback"}}})
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "How is this built?", Kind: "question"}).(Task)
	before := h.view(t).Agents[0]
	if before.Model != "test/pinned" {
		t.Fatal("fixture did not set model")
	}
	check(t, h.change(t, "PATCH", "tasks", task.ID, "", map[string]any{"thinking": "high"}))
	after := h.take(t)[0].Job
	t.Logf("before model=%q thinking=%q, after model=%q thinking=%q", before.Model, before.Thinking, after.Model, after.Thinking)
	if after.Model != "test/pinned" || after.Thinking != "high" {
		t.Error("changing only thinking discarded role model")
	}
}

func TestRuntimeReviewModelOnlyPatch(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.project(t)
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "test/primary", Thinking: "high", Failover: []string{"test/other", "test/last"}}})
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "How is this built?", Kind: "question", MaxRetries: 1}).(Task)
	check(t, h.change(t, "PATCH", "tasks", task.ID, "", map[string]any{"model": "test/other"}))
	run := h.take(t)[0]
	if run.Job.Thinking != "high" {
		t.Errorf("changing only model discarded thinking, job.Thinking=%q", run.Job.Thinking)
	}
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_429", Retryable: true}})
	agent := h.view(t).Agents[0]
	if agent.Model != "test/last" {
		t.Errorf("retry reuses failed selected model %q, remaining=%v", agent.Model, agent.Failover)
	}
}

func TestRuntimeReviewSessionFailoverAfterChange(t *testing.T) {
	h, now := reviewClock(t)
	p := h.project(t)
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "test/primary", Thinking: "high", Failover: []string{"test/other", "test/last"}}})
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "How is this built?", Kind: "question", MaxRetries: 1})
	sid := h.view(t).Sessions[0].ID
	check(t, h.change(t, "PATCH", "sessions", sid, "", map[string]any{"model": "test/other"}))
	run := h.take(t)[0]
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_503", Retryable: true}})
	*now = now.Add(11 * time.Second)
	retry := h.take(t)[0]
	if retry.Job.Model != "test/last" {
		t.Errorf("original=%q, retry=%q, expected next distinct fallback", run.Job.Model, retry.Job.Model)
	}
}

func TestRuntimeReviewAutomaticKitEligibility(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.submit(t, "projects", Project{Name: "mixed", Path: t.TempDir(), Paths: map[string]string{"remote": "demo"}}).(Project)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Caps.Models = []omp.Model{{Provider: "test", ID: "requested"}}
		n.Caps.Superkit = false
		q.put("worker", "local", "", n)
		n.Name, n.ID, n.Host, n.Root, n.Identity = "remote", "remote", "builder", "/work", "other-test"
		n.Caps.Models = []omp.Model{{Provider: "test", ID: "other"}}
		n.Caps.Superkit = true
		n.Tools = []string{"superkit"}
		q.put("worker", "remote", "", n)
	})
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"superkit": true}))
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Refactor one service", Kind: "refactor", AgentCount: 1, Model: "test/requested"}).(Task)
	runs := h.take(t)
	if len(runs) != 1 || runs[0].WorkerID != "local" || routing.NeedsSuperkit(runs[0].Job.Workflow) {
		t.Errorf("a matching worker exists for the exact model and base OMP. auto=%q, runs=%d status=%s reason=%q", task.Workflow, len(runs), h.view(t).Tasks[0].Status, h.view(t).Tasks[0].Reason)
	}
}

func TestRuntimeReviewReviewRetry(t *testing.T) {
	h, now := reviewClock(t)
	p := h.submit(t, "projects", Project{Name: "review", Path: t.TempDir(), Worktree: true}).(Project)
	reviewPolicy(t, h, map[string]routing.Role{"reviewer": {Model: "test/auditor", Thinking: "high", Failover: []string{"test/backup"}}})
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "Edit one line", MaxRetries: 1}).(Task)
	sha := strings.Repeat("1", 40)
	h.job(t, "run", worker.Snapshot{SHA: sha, Worktree: gitops.Worktree{Base: strings.Repeat("2", 40), SHA: sha, Branch: "catdori/" + task.ID}})
	first := h.take(t)[0]
	if first.Job.Mode != "review" || first.Job.Model != "test/auditor" {
		t.Fatal("fixture missing review")
	}
	h.job(t, "review", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_503", Retryable: true}, Error: "provider unavailable"})
	*now = now.Add(11 * time.Second)
	runs := h.take(t)
	if len(runs) != 1 || runs[0].Job.Mode != "review" || runs[0].Job.SHA != sha || runs[0].Job.Model != "test/backup" {
		t.Errorf("configured read-only reviewer failover missing. jobs=%d task=%s", len(runs), h.view(t).Tasks[0].Status)
	}
}

func TestRuntimeReviewUsageLimitClears(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "What is this?"})
	first := h.take(t)[0]
	h.finish(t, first, omp.Event{Kind: "state", State: &omp.State{SessionID: first.Job.Session, Model: "test/first", UsageLimit: "low_priority", ResetsAt: 100}}, omp.Event{Kind: "state", State: &omp.State{SessionID: first.Job.Session, Model: "test/second"}})
	s := h.view(t).Sessions[0]
	if s.Model != "test/second" || s.Limit != "" || s.ResetsAt != 0 {
		t.Errorf("state retained former model quota, model=%q limit=%q reset=%d", s.Model, s.Limit, s.ResetsAt)
	}
}

func TestRuntimeReviewBudgetDecimal(t *testing.T) {
	h, _ := reviewClock(t)
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 0.30, "monthly_budget": 2}))
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "What is this?", EstimateUSD: 0.10})
	h.finish(t, h.take(t)[0], omp.Event{Kind: "usage", Model: "test/first", Usage: &omp.Usage{Total: 10, CostUSD: 0.10, CostKnown: true}})
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "What is next?", EstimateUSD: 0.20})
	h.test(t, func(q *transaction) {
		remaining, _ := q.remaining(must[Settings](q, "settings", "global"))
		t.Logf("remaining %.18g, estimate %.18g", remaining, 0.2)
	})
	runs := h.take(t)
	if len(runs) != 1 || math.Abs(runs[0].Job.TurnBudget-0.20) > 1e-12 || runs[0].Job.MaxCost != 0 {
		t.Errorf("exact decimal estimate rejected, runs=%d reason=%q", len(runs), h.view(t).Tasks[0].Reason)
	}
}

func TestRuntimeReviewResumedAccounting(t *testing.T) {
	h, now := reviewClock(t)
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 1.0, "monthly_budget": 1.25}))
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "What is this?", EstimateUSD: 0.5})
	first := h.take(t)[0]
	h.finish(t, first, omp.Event{Kind: "usage", Model: "test/first", Usage: &omp.Usage{Input: 5, Output: 5, Total: 10, CostUSD: 0.50, CostKnown: true}})
	check(t, h.change(t, "POST", "sessions", first.Job.Session, "message", map[string]string{"text": "continue"}))
	next := h.take(t)[0]
	if next.Job.TurnBudget != .5 || next.Job.MaxCost != 0 || next.Job.Session != first.Job.Session {
		t.Fatal("resume must reserve only the new turn")
	}
	h.finish(t, next, omp.Event{Kind: "usage", Model: "test/first", Usage: &omp.Usage{Input: 5, Output: 5, Total: 10, CostUSD: 0.50, CostKnown: true}})
	check(t, h.change(t, "POST", "sessions", first.Job.Session, "message", map[string]string{"text": "continue again"}))
	if len(h.take(t)) > 0 {
		t.Fatal("overspent daily")
	}
	*now = now.Add(24 * time.Hour)
	h.online(t)
	if len(h.take(t)) > 0 {
		t.Fatal("overspent monthly")
	}
	*now = now.AddDate(0, 1, 0)
	h.online(t)
	third := h.take(t)
	if len(third) != 1 || third[0].Job.TurnBudget != .5 || third[0].Job.MaxCost != 0 {
		t.Fatalf("wrong cap after monthly reset")
	}
	view := h.view(t)
	if view.Sessions[0].Tokens != 20 || view.Tasks[0].Cost != 1 || len(view.Usage) != 2 || slices.ContainsFunc(view.Usage, func(u Usage) bool { return !u.CostKnown }) {
		t.Fatalf("accounting mismatch")
	}
}
func TestRuntimeReviewAvailableFallback(t *testing.T) {
	h, now := reviewClock(t)
	p := h.project(t)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Caps.Models = []omp.Model{{Provider: "test", ID: "primary"}, {Provider: "test", ID: "available"}}
		q.put("worker", "local", "", n)
	})
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "test/primary", Thinking: "medium", Failover: []string{"test/unavailable", "test/available"}}})
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Which models?", MaxRetries: 2})
	first := h.take(t)[0]
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_503", Retryable: true, Usage: omp.Usage{Total: 15, CostKnown: true, CostUSD: 0.00002}}, Error: "provider unavailable"})
	*now = now.Add(11 * time.Second)
	runs := h.take(t)
	if len(runs) != 1 || runs[0].Job.Model != "test/available" || runs[0].WorkerID != first.WorkerID || !runs[0].Job.RequireHistory {
		v := h.view(t)
		t.Fatalf("usable failover unavailable, jobs=%d model=%s remaining=%v state=%s reason=%s", len(runs), v.Agents[0].Model, v.Agents[0].Failover, v.Tasks[0].Status, v.Tasks[0].Reason)
	}
}

// A shutdown persistence failure can accompany a transient provider error.
// A retry or failover could duplicate a turn whose history was never saved.
func TestSessionPersistenceStopsAutomaticRetry(t *testing.T) {
	for _, code := range []string{omp.SessionPersistenceCode, omp.SessionShutdownCode} {
		t.Run(code, func(t *testing.T) {
			h, now := reviewClock(t)
			p := h.project(t)
			reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "test/primary", Failover: []string{"test/backup"}}})
			h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Validate the reply.", MaxRetries: 2})
			first := h.take(t)[0]
			h.job(t, "run", worker.Snapshot{
				State: worker.Failed, Error: "OMP HTTP 503 service unavailable\nOMP shutdown: could not persist the session",
				Result: omp.Result{Code: code, Usage: omp.Usage{Total: 15, CostKnown: true, CostUSD: 0.00002}},
			})
			*now = now.Add(31 * time.Second)
			runs := h.take(t)
			v := h.view(t)
			if len(runs) != 0 || v.Tasks[0].Status != Failed || v.Agents[0].Model != first.Job.Model {
				t.Fatalf("retried a session with uncertain history: jobs=%d status=%s model=%s", len(runs), v.Tasks[0].Status, v.Agents[0].Model)
			}
			if len(v.Usage) != 1 || v.Sessions[0].Tokens != 15 {
				t.Fatal("lost accounting for a failed session")
			}
		})
	}
}

func TestExhaustedRetryKeepsCharges(t *testing.T) {
	verifyManualRetry(t, omp.RetryExhaustedCode, true)
}

func TestUnconfirmedCostKeepsCharges(t *testing.T) {
	verifyManualRetry(t, omp.CostUnconfirmedCode, false)
}

func verifyManualRetry(t *testing.T, code string, known bool) {
	t.Helper()
	h, now := reviewClock(t)
	p := h.project(t)
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "test/primary", Failover: []string{"test/backup"}}})
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Report status", MaxRetries: 2}).(Task)
	first := h.take(t)[0]
	h.job(t, "run", worker.Snapshot{
		State: worker.Failed, Error: "HTTP 503 during a retry",
		Result: omp.Result{Code: code, Usage: omp.Usage{Total: 60, CostUSD: 0.00008, CostKnown: known, TokensMissing: !known}},
	})
	*now = now.Add(time.Minute)
	h.online(t) // Refresh the worker heartbeat after advancing the clock.
	runs := h.take(t)
	v := h.view(t)
	if len(runs) != 0 || v.Tasks[0].Status != Failed || v.Agents[0].Model != first.Job.Model ||
		v.Sessions[0].Tokens != 60 || v.Tasks[0].Cost != 0.00008 || v.Tasks[0].CostKnown != known {
		t.Fatal("lost charges or automatically retried failed response")
	}
	check(t, h.change(t, "POST", "tasks", task.ID, "retry", nil))
	runs = h.take(t)
	if len(runs) != 1 || runs[0].ID == first.ID || runs[0].Job.Model != first.Job.Model || runs[0].Job.Session != first.Job.Session || !runs[0].Job.RequireHistory {
		t.Fatal("expected an explicit retry in the same session")
	}
}
