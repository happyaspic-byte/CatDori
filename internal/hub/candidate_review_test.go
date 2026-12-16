package hub

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func TestCandidateNoticeBoundBeforeRestart(t *testing.T) {
	for _, same := range []bool{false, true} {
		t.Run(fmt.Sprintf("same route %v", same), func(t *testing.T) {
			checkNoticeDelivery(t, same)
		})
	}
}
func checkNoticeDelivery(t *testing.T, same bool) {
	start := newTestHub(t)
	p := start.project(t)
	cfg, home := start.config, start.home
	check(t, start.Close())
	cfg.Messaging = messaging.Config{Telegram: &messaging.Bot{Token: "fixture-old", Routes: []messaging.Route{{ProjectID: p.ID, Main: "1001", Users: map[string]string{"2001": "admin"}}}}}
	h, err := New(t.Context(), home, cfg)
	check(t, err)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Synthetic message under previous service"}).(Task)
	check(t, h.change(t, "POST", "tasks", task.ID, "cancel", nil))
	check(t, h.Close())
	if !same {
		cfg.Messaging = messaging.Config{Slack: &messaging.Bot{Token: "fixture-new", AppToken: "fixture-app", Routes: []messaging.Route{{ProjectID: p.ID, Main: "CABC", Users: map[string]string{"UABC": "admin"}}}}}
	}
	h, err = New(t.Context(), home, cfg)
	check(t, err)
	defer h.Close()
	h.online(t)
	check(t, h.duty(t.Context()))
	h.wg.Wait()
	var count int
	if same {
		check(t, h.db.QueryRow("SELECT count(*) FROM msg_tx WHERE service='telegram' AND state='pending' AND cast(body AS TEXT) LIKE '%Synthetic message%'").Scan(&count))
		if count != 2 {
			t.Fatalf("wanted 2 unchanged notices after restart, got %d", count)
		}
		return
	}
	check(t, h.db.QueryRow("SELECT count(*) FROM msg_tx WHERE service='slack' AND state='pending' AND cast(body AS TEXT) LIKE '%Synthetic message%'").Scan(&count))
	if count != 0 {
		t.Fatalf("%d notices produced under old Telegram route queued for newly configured Slack route", count)
	}
}

func TestCandidateIndependentReviewer(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Refactor module", Workflow: "none", Kind: "refactor", AgentCount: 2}).(Task)
	r := h.take(t)[0]
	if r.Job.ReadOnly {
		t.Fatal("writer missing")
	}
	h.finish(t, r)
	rv := h.take(t)[0]
	if !rv.Job.ReadOnly || rv.Job.Role != "reviewer" || rv.Job.Session == r.Job.Session {
		t.Fatalf("reviewer missing %+v", rv.Job)
	}
	if err := h.change(t, "POST", "sessions", rv.Job.Session, "message", map[string]string{"text": "Check imports first"}); err == nil {
		t.Errorf("non-worktree independent reviewer accepted a steering control")
	}
	h.job(t, "run", worker.Snapshot{Result: omp.Result{Text: "Blocking regression detected. CATDORI_REJECT"}})
	final := h.view(t).Tasks[0]
	if final.ID != task.ID || final.Status == Completed {
		t.Errorf("reviewer reported regression, task finalized as %q with result %q", final.Status, final.Result)
	}
}

func TestCandidateLostUnpricedAttempt(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Review cost"})
	r := h.take(t)[0]
	h.test(t, func(q *transaction) {
		check(t, q.receipt(r, worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Running, Stage: "omp", Cursor: 1, Events: []worker.Event{{Seq: 1, Event: omp.Event{Kind: "ready", State: &omp.State{Model: "test/local"}}}}}, true))
		r.Cursor = 1
		check(t, q.receipt(r, worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Lost, Stage: "omp", Cursor: 1, Error: "worker exited without a receipt"}, true))
	})
	v := h.view(t)
	if v.Tasks[0].CostKnown || v.Sessions[0].CostKnown || len(v.Usage) == 0 {
		t.Fatalf("lost executor after ready, task cost known=%t session cost known=%t usage items=%d", v.Tasks[0].CostKnown, v.Sessions[0].CostKnown, len(v.Usage))
	}
}

func TestCandidateIncompleteUsageAfterCancellation(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"daily_budget": 1.0}))
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Report on files", EstimateUSD: 1}).(Task)
	r := h.take(t)[0]
	delta := omp.Usage{Input: 10, Output: 10, Total: 20, CostUSD: 0.5, CostKnown: true}
	both := omp.Usage{Input: 20, Output: 20, Total: 40, CostUSD: 1.0, CostKnown: true}
	h.test(t, func(q *transaction) {
		check(t, q.receipt(r, worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Running, Stage: "omp", Cursor: 1, Events: []worker.Event{{Seq: 1, Event: omp.Event{Kind: "usage", Model: "test/local", Usage: &delta}}}}, true))
	})
	check(t, h.change(t, "POST", "tasks", task.ID, "cancel", nil))
	r.Cursor = 1
	h.test(t, func(q *transaction) {
		check(t, q.receipt(r, worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Canceled, Stage: "omp", Cursor: 1, Result: omp.Result{Usage: both, State: omp.State{Model: "test/local"}}}, true))
	})
	v := h.view(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Another job", EstimateUSD: 0.5})
	runs := h.take(t)
	if v.Tasks[0].Cost != 1.0 || v.Sessions[0].Tokens != 40 || len(runs) > 0 {
		t.Fatalf("worker reported $1 and 40 tokens, hub charged $%g and %d tokens. New jobs admitted on $1 budget: %d", v.Tasks[0].Cost, v.Sessions[0].Tokens, len(runs))
	}
}

func TestAPIRequiresExplicitScheduleActivation(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	s := h.submit(t, "schedules", map[string]any{"project_id": p.ID, "name": "inspect", "prompt": "Which command?", "cron": "0 * * * *"}).(Schedule)
	if s.Enabled {
		t.Fatal("new schedule activated without explicit opt in")
	}
	check(t, h.change(t, "PATCH", "schedules", s.ID, "", map[string]any{"enabled": true}))
	if !h.view(t).Schedules[0].Enabled {
		t.Fatal("explicit activation was ignored")
	}
}

func TestWorkspaceReviewMustApproveTask(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "refactor", AgentCount: 2, Workflow: "none", Prompt: "Refactor code"}).(Task)
	h.job(t, "run", worker.Snapshot{Result: omp.Result{Text: "private handoff from writer"}})
	run := h.take(t)[0]
	if !strings.Contains(run.Job.Prompt, "CATDORI_APPROVE "+task.ID) || strings.Contains(run.Job.Prompt, "private handoff from writer") {
		t.Fatal("reviewer needs an isolated task verdict")
	}
	h.job(t, "run", worker.Snapshot{Result: omp.Result{Text: "Inspected the files.\nCATDORI_APPROVE " + task.ID}})
	got := h.view(t).Tasks[0]
	if got.Status != Completed || got.Commit != "" || got.Result != "private handoff from writer" {
		t.Fatal(got)
	}
	v, err := h.query(t.Context(), admin, "tasks", task.ID, "evidence")
	check(t, err)
	e := v.(evidence)
	if e.Author == "" || e.Reviewer == "" || e.Author == e.Reviewer || e.ReviewSHA != "" {
		t.Fatal(e)
	}
}

func TestCandidateSteerAfterCompletedTurn(t *testing.T) {
	for _, stage := range []string{"finalize", "commit", "verify"} {
		t.Run(stage, func(t *testing.T) { checkClosedTurn(t, stage) })
	}
}

func checkClosedTurn(t *testing.T, stage string) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "project", Path: t.TempDir(), Worktree: true, Test: []string{"make", "check"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "Update report"}).(Task)
	r := h.take(t)[0]
	h.test(t, func(q *transaction) {
		check(t, q.receipt(r, worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Running, Stage: stage, Cursor: 1, Events: []worker.Event{{Seq: 1, Event: omp.Event{Kind: "assistant", Text: "earlier answer"}}}}, true))
	})
	reply, err := h.handleMessenger(t.Context(), messaging.Request{Key: "followup", Service: "telegram", UserID: "1", Role: "operator", ProjectID: p.ID, TaskID: task.ID, Conversation: "chat", Action: "chat", Text: "Include a summary"})
	check(t, err)
	if reply.TaskID == task.ID {
		t.Fatalf("steering during %s was accepted as %q after OMP completed", stage, reply.Text)
	}
}

func TestCandidateAmbiguousStartThenRejection(t *testing.T) {
	h, now := reviewClock(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "Update report"}).(Task)
	first := h.take(t)[0]
	starts, fences := 0, 0
	h.transport.start = func(_ context.Context, _ worker.Target, j worker.Job) (worker.Snapshot, error) {
		starts++
		if j.ID != first.ID {
			t.Fatalf("unexpected attempt %s", j.ID)
		}
		if starts == 1 {
			return worker.Snapshot{}, errors.New("lost start reply")
		}
		return worker.Snapshot{}, fmt.Errorf("%w: checkout unavailable", worker.ErrRejected)
	}
	h.transport.control = func(_ context.Context, _ worker.Target, id string, c omp.Control) error {
		if id == first.ID && c.Kind == "cancel" {
			fences++
		}
		return nil
	}
	h.transport.poll = func(_ context.Context, _ worker.Target, _ string, _ int64) (worker.Snapshot, error) {
		return worker.Snapshot{}, worker.ErrNotFound
	}
	check(t, h.reconcile(t.Context(), first.ID))
	*now = now.Add(2 * time.Second)
	check(t, h.reconcile(t.Context(), first.ID))
	if runs := h.take(t); fences != 1 || len(runs) != 1 || runs[0].ID != first.ID || !runs[0].Fencing {
		t.Fatal("rejected retransmission failed to retain and fence the original owner")
	}
	if err := h.change(t, "POST", "tasks", task.ID, "retry", nil); err == nil {
		t.Fatal("replacement allowed before final receipt")
	}
	// The cancellation can arrive after successful completion. Preserve that
	// result even when an earlier Poll reported that the ID was not present.
	*now = now.Add(5 * time.Second)
	h.transport.poll = func(_ context.Context, target worker.Target, key string, _ int64) (worker.Snapshot, error) {
		return worker.Snapshot{ID: key, Identity: target.Identity, State: worker.Succeeded, Result: omp.Result{Text: "original result"}}, nil
	}
	check(t, h.reconcile(t.Context(), first.ID))
	got := h.view(t).Tasks[0]
	if got.Status != Completed || got.Result != "original result" || starts != 2 || got.Attempts != 1 {
		t.Fatal(got)
	}
}

func TestCandidateMainChatPolicyChange(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	req := messaging.Request{Key: "one", Service: "telegram", UserID: "1", Role: "operator", ProjectID: p.ID, Conversation: "room", Action: "chat", Text: "Summarize the project"}
	first, err := h.handleMessenger(t.Context(), req)
	check(t, err)
	h.finish(t, h.take(t)[0])
	check(t, h.change(t, "PATCH", "projects", p.ID, "", map[string]any{"worktree": true}))
	for _, key := range []string{"two", "three"} {
		req.Key = key
		req.Text = "Describe the architecture of the current project"
		next, err := h.handleMessenger(t.Context(), req)
		check(t, err)
		if next.TaskID != "" && next.TaskID != first.TaskID {
			return
		}
		t.Logf("new chat reply: %q", next.Text)
	}
	t.Fatal("no way to start a fresh main chat after the idle project policy changed")
}

func TestCandidateMergeReceiptIdentity(t *testing.T) {
	h, task, f := deliveryReady(t, true)
	check(t, h.syncPull(t.Context(), task.ID))
	f.pass = true
	check(t, h.syncPull(t.Context(), task.ID))
	if !f.merged || f.puts != 1 {
		t.Fatal("fixture not merged")
	}
	confirmed := f.merge
	f.merge = strings.Repeat("9", 40)
	check(t, h.syncPull(t.Context(), task.ID))
	if runs := h.take(t); len(runs) == 1 && runs[0].Job.Mode == "regression" && runs[0].Job.SHA == f.merge {
		t.Fatalf("confirmed merge %s was replaced by conflicting %s on first reconciliation", confirmed, f.merge)
	}
}

func TestCandidateRecheckAfterExtendedRegression(t *testing.T) {
	h, task, f := deliveryReady(t, true)
	check(t, h.syncPull(t.Context(), task.ID))
	f.pass = true
	check(t, h.syncPull(t.Context(), task.ID))
	check(t, h.syncPull(t.Context(), task.ID))
	if !f.merged || f.puts != 1 {
		t.Fatal("fixture not merged")
	}
	run := h.take(t)[0]
	if run.Job.Mode != "regression" {
		t.Fatalf("expected regression, got %q", run.Job.Mode)
	}
	f.checks = "failure"
	h.clock = func() time.Time { return time.Now().Add(2 * time.Hour) }
	h.online(t)
	reads := f.reads
	v := h.view(t)
	check(t, h.change(t, "POST", "pulls", v.Pulls[0].ID, "refresh", nil))
	check(t, h.syncPull(t.Context(), task.ID))
	h.job(t, "regression", worker.Snapshot{SHA: f.merge, Test: proof(f.merge)})
	if current := h.view(t).Tasks[0]; current.Status == Review {
		check(t, h.syncPull(t.Context(), task.ID))
	}
	if v := h.view(t); v.Tasks[0].Status == Queued {
		h.job(t, "cleanup", worker.Snapshot{SHA: f.head})
	}
	v = h.view(t)
	if v.Tasks[0].Status == Completed {
		t.Fatalf("CI changed to failure during a 2-hour regression and a refresh was accepted, saw %d subsequent PR reads. Completed using cached %q", f.reads-reads, v.Pulls[0].CI)
	}
}

func TestUnpricedInterruptionRequiresReadiness(t *testing.T) {
	for _, tc := range []struct {
		state string
		ready bool
	}{
		{worker.Canceled, true}, {worker.Failed, true}, {worker.Canceled, false}, {worker.Failed, false},
	} {
		t.Run(fmt.Sprintf("%s ready %v", tc.state, tc.ready), func(t *testing.T) {
			h := newTestHub(t)
			h.online(t)
			p := h.project(t)
			task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Report on files", MaxRetries: 0}).(Task)
			r := h.take(t)[0]
			if tc.state == worker.Canceled {
				check(t, h.change(t, "POST", "tasks", task.ID, "cancel", nil))
			}
			terminal := worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: tc.state, Stage: "omp", Error: "interrupted"}
			if tc.ready {
				terminal.Cursor = 1
				terminal.Events = []worker.Event{{Seq: 1, Event: omp.Event{Kind: "ready", State: &omp.State{Model: "test/local"}}}}
			}
			h.test(t, func(q *transaction) { check(t, q.receipt(r, terminal, true)) })
			v := h.view(t)
			if tc.ready {
				if len(v.Usage) != 1 || v.Usage[0].CostKnown || !v.Usage[0].TokensMissing || v.Usage[0].Cost != 0 || v.Tasks[0].CostKnown || v.Sessions[0].CostKnown {
					t.Fatal("an interruption after readiness requires one unknown usage record")
				}
			} else if len(v.Usage) != 0 || !v.Tasks[0].CostKnown || !v.Sessions[0].CostKnown {
				t.Fatal("preflight interruption incorrectly marked as unpriced inference")
			}
			check(t, h.change(t, "POST", "tasks", task.ID, "retry", nil))
			next := h.take(t)
			if len(next) != 1 || next[0].Job.RequireHistory {
				t.Fatal("an unknown price is not evidence of a stored transcript")
			}
		})
	}
}

// A journal callback can lose its acknowledgement after the event commits.
// A bounded receipt may instead carry only a prefix of the pending charges.
func TestUsageReceiptAlreadyJournaled(t *testing.T) {
	for _, extra := range []int64{0, 2} {
		h := newTestHub(t)
		h.online(t)
		p := h.project(t)
		task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Report on files"}).(Task)
		r := h.take(t)[0]
		delta := omp.Usage{Input: 2, Total: 2, CostUSD: 0.25, CostKnown: true}
		snap := worker.Snapshot{
			ID: r.ID, Identity: r.Target.Identity, State: worker.Canceled, Stage: "omp", Cursor: 1,
			Events: []worker.Event{{Seq: 1, Event: omp.Event{Kind: "usage", Model: "test/local", Usage: &delta}}},
			Result: omp.Result{State: omp.State{Model: "test/final"}, Usage: delta,
				Unstreamed: []omp.ModelUsage{{Model: "test/local", Usage: delta}}},
		}
		for range extra {
			check(t, snap.Result.Usage.Add(delta))
		}
		check(t, h.change(t, "POST", "tasks", task.ID, "cancel", nil))
		h.test(t, func(q *transaction) {
			check(t, q.receipt(r, snap, true))
			check(t, q.receipt(r, snap, true))
		})
		v := h.view(t)
		if v.Tasks[0].Cost != snap.Result.Usage.CostUSD || v.Sessions[0].Tokens != snap.Result.Usage.Total ||
			len(v.Usage) != 1+min(int(extra), 1) {
			t.Fatalf("extra=%d recorded usage %#v", extra, v.Usage)
		}
	}
}
