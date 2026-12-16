package hub

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// The simulated repository owns the true PR state. Failures can hide the
// outcome of a write from the hub without changing the repository's view.
type deliveryAPI struct {
	*ghSim
	moveAt, reads, posts, puts int
	checks, drop               string
}

func (f *deliveryAPI) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/pulls/1") {
		f.reads++
		if f.reads == f.moveAt {
			f.head = strings.Repeat("4", 40)
		}
	}
	if f.moveAt != 0 && f.reads >= f.moveAt && strings.HasSuffix(r.URL.Path, "/check-runs") {
		// A transient failure must not mask a change already seen on the PR.
		return nil, io.ErrUnexpectedEOF
	}
	if r.Method == http.MethodPost {
		f.posts++
	}
	if r.Method == http.MethodPut {
		f.puts++
		if f.drop == "request" {
			return nil, io.ErrUnexpectedEOF
		}
	}
	resp, err := f.ghSim.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	if f.checks != "" && strings.HasSuffix(r.URL.Path, "/check-runs") {
		resp.Body.Close()
		body := `{"total_count":0,"check_runs":[]}`
		if f.checks != "missing" {
			body = fmt.Sprintf(`{"total_count":1,"check_runs":[{"id":1,"name":"verify","head_sha":%q,"status":"completed","conclusion":%q}]}`, f.head, f.checks)
		}
		resp.Body = io.NopCloser(strings.NewReader(body))
		resp.ContentLength = int64(len(body))
	}
	if f.drop == "merge" && r.Method == http.MethodPut || f.drop == "create" && r.Method == http.MethodPost {
		resp.Body.Close()
		return nil, io.ErrUnexpectedEOF
	}
	return resp, nil
}

func deliveryReady(t *testing.T, auto bool) (*Hub, Task, *deliveryAPI) {
	t.Helper()
	h := newTestHub(t)
	h.online(t)
	project := Project{Name: "demo", Path: t.TempDir(), Repo: "example/test", Base: "main",
		Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: auto}
	if auto {
		project.RequiredChecks = []string{"verify"}
	}
	p := h.submit(t, "projects", project).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Change file", Kind: "edit"}).(Task)
	f := &deliveryAPI{ghSim: &ghSim{taskID: task.ID, head: strings.Repeat("1", 40), base: strings.Repeat("2", 40), merge: strings.Repeat("3", 40)}}
	h.github = gitops.GitHub{Token: "simulated", Transport: f}
	h.job(t, "run", worker.Snapshot{SHA: f.head, Test: proof(f.head), Worktree: gitops.Worktree{Base: f.base, SHA: f.head, Branch: "catdori/" + task.ID}})
	h.job(t, "review", worker.Snapshot{SHA: f.head, Result: omp.Result{Text: "CATDORI_APPROVE " + f.head}})
	h.job(t, "push", worker.Snapshot{SHA: f.head})
	return h, task, f
}

func TestDeliveryHeadChangedInFlight(t *testing.T) {
	for _, tc := range []struct {
		name         string
		read, writes int
	}{
		{"before CI", 1, 0}, {"during observation", 2, 0}, {"before merge checks", 3, 0},
		{"before write", 5, 0}, {"during confirmation", 6, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, task, f := deliveryReady(t, true)
			check(t, h.syncPull(t.Context(), task.ID))
			f.reads, f.moveAt, f.pass = 0, tc.read, true
			check(t, h.syncPull(t.Context(), task.ID))
			current := h.view(t).Tasks[0]
			v, err := h.query(t.Context(), admin, "tasks", task.ID, "evidence")
			check(t, err)
			e := v.(evidence)
			if f.puts != tc.writes || f.reads < tc.read || current.Status != Failed || e.TestSHA != "" || e.ReviewSHA != "" {
				t.Fatalf("observed a new head at read %d, task=%s test=%q review=%q merge requests=%d", tc.read, current.Status, e.TestSHA, e.ReviewSHA, f.puts)
			}
			if e.Uncertain != (tc.writes > 0) {
				t.Fatalf("uncertain=%t after %d merge requests", e.Uncertain, tc.writes)
			}
		})
	}
}

func TestDeliveryLostWriteAcknowledgement(t *testing.T) {
	for _, scenario := range []string{"create", "merge", "request"} {
		t.Run(scenario, func(t *testing.T) {
			h, task, f := deliveryReady(t, true)
			f.drop = scenario
			check(t, h.syncPull(t.Context(), task.ID))
			f.pass = true
			check(t, h.syncPull(t.Context(), task.ID))
			check(t, h.Close())
			h2, err := New(t.Context(), h.home, h.config)
			check(t, err)
			defer h2.Close()
			h2.github = h.github
			h2.online(t)
			for range 3 {
				check(t, h2.syncPull(t.Context(), task.ID))
			}
			if f.posts != 1 || f.puts != 1 {
				t.Fatalf("expected one creation and one merge request, got %d and %d", f.posts, f.puts)
			}
			if scenario == "request" {
				if current := h2.view(t).Tasks[0]; current.Status != Review || !strings.Contains(current.Reason, "uncertain") {
					t.Fatal(current.Status, current.Reason)
				}
				return
			}
			h2.job(t, "regression", worker.Snapshot{SHA: f.merge, Test: proof(f.merge)})
			check(t, h2.syncPull(t.Context(), task.ID))
			h2.job(t, "cleanup", worker.Snapshot{SHA: f.head})
			if current := h2.view(t).Tasks[0]; current.Status != Completed {
				t.Fatal(current.Status, current.Reason)
			}
		})
	}
}

func TestDeliveryManualMergeNeedsCIWithoutNamedChecks(t *testing.T) {
	for _, scenario := range []string{"missing", "skipped", "neutral", "failure", "pending"} {
		t.Run(scenario, func(t *testing.T) {
			h, task, f := deliveryReady(t, false)
			if scenario != "pending" {
				f.checks = scenario
			}
			check(t, h.syncPull(t.Context(), task.ID))
			f.merged = true
			check(t, h.syncPull(t.Context(), task.ID))
			h.job(t, "regression", worker.Snapshot{SHA: f.merge, Test: proof(f.merge)})
			got := h.view(t)
			if got.Tasks[0].Status != Review || len(h.take(t)) != 0 {
				t.Fatalf("expected a hold before cleanup with CI=%s, task=%s", got.Pulls[0].CI, got.Tasks[0].Status)
			}
			f.pass, f.checks = true, ""
			check(t, h.syncPull(t.Context(), task.ID))
			h.job(t, "cleanup", worker.Snapshot{SHA: f.head})
			if got = h.view(t); got.Tasks[0].Status != Completed || got.Pulls[0].CI != "success" || f.puts != 0 {
				t.Fatal("manual merge did not settle on passing CI without another merge attempt")
			}
		})
	}
}

func TestDeliveryAutoPRRejectsQualifiedBase(t *testing.T) {
	h := newTestHub(t)
	p := Project{Name: "demo", Path: t.TempDir(), Repo: "example/test", Test: []string{"make", "check"}, Worktree: true, AutoPR: true}
	for _, base := range []string{"refs/heads/main", "refs/remotes/origin/main", "origin/main"} {
		p.Base = base
		if err := h.change(t, "POST", "projects", "", "", p); err == nil {
			t.Fatalf("accepted %q for auto publication", base)
		}
	}
	p.Base = "release/1.0"
	check(t, h.change(t, "POST", "projects", "", "", p))
}

func TestDeliveryPauseThenExecutorLost(t *testing.T) {
	checkInterruptedAttempt(t, worker.Snapshot{State: worker.Lost, Error: "worker exited without a receipt"})
}

func TestSessionPersistenceDuringPause(t *testing.T) {
	for _, code := range []string{omp.SessionPersistenceCode, omp.SessionShutdownCode} {
		for _, state := range []string{worker.Failed, worker.Canceled} {
			t.Run(code+"/"+state, func(t *testing.T) {
				checkInterruptedAttempt(t, worker.Snapshot{
					State: state, Error: "worker interrupted", Result: omp.Result{Code: code},
				})
			})
		}
	}
}

func checkInterruptedAttempt(t *testing.T, end worker.Snapshot) {
	t.Helper()
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "Change file", MaxRetries: 1}).(Task)
	a := h.take(t)[0]
	h.transport.start = func(ctx context.Context, w worker.Target, j worker.Job) (worker.Snapshot, error) {
		return worker.Snapshot{ID: j.ID, Identity: w.Identity, State: worker.Running, Heartbeat: h.clock(), Progress: h.clock(), Stage: "omp"}, nil
	}
	h.transport.control = func(context.Context, worker.Target, string, omp.Control) error { return nil }
	h.transport.poll = func(ctx context.Context, w worker.Target, id string, cursor int64) (worker.Snapshot, error) {
		end.ID, end.Identity = id, w.Identity
		return end, nil
	}
	check(t, h.reconcile(t.Context(), a.ID))
	check(t, h.change(t, "POST", "tasks", task.ID, "pause", nil))
	check(t, h.reconcile(t.Context(), a.ID))
	current := h.view(t).Tasks[0]
	err := h.change(t, "POST", "tasks", task.ID, "resume", nil)
	if current.Status != Failed || err == nil || len(h.take(t)) != 0 {
		t.Fatalf("interruption left task %s (%q), ordinary resume returned %v", current.Status, current.Reason, err)
	}
	if end.Result.HistoryUncertain() {
		v, err := h.query(t.Context(), admin, "tasks", task.ID, "attempts")
		check(t, err)
		rows := v.([]AttemptReport)
		if len(rows) != 1 || !strings.HasPrefix(rows[0].Error, "unconfirmed OMP session history") || rows[0].Error != current.Reason {
			t.Fatalf("missing history warning: task=%q attempts=%v", current.Reason, rows)
		}
	}
	check(t, h.change(t, "POST", "tasks", task.ID, "retry", nil))
	if runs := h.take(t); len(runs) != 1 || runs[0].ID == a.ID || runs[0].TaskID != task.ID {
		t.Fatal("explicit retry did not create one fresh attempt")
	}
}
