package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

var admin = User{"admin", "admin"}

func check(t testing.TB, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func newTestHub(t testing.TB) *Hub {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "hub")
	check(t, instance.Init(dir, "127.0.0.1:7737"))
	cfg, e := instance.Load(dir)
	check(t, e)
	h, e := New(t.Context(), dir, cfg)
	check(t, e)
	t.Cleanup(func() { h.Close() })
	return h
}
func (h *Hub) test(t testing.TB, fn func(q *transaction)) {
	t.Helper()
	check(t, h.run(t.Context(), func(q *transaction) error { fn(q); return nil }))
}
func (h *Hub) online(t testing.TB) {
	t.Helper()
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Status = "online"
		n.Identity = "local-test"
		n.CPU = 10
		n.CPUs = 8
		n.MemoryMB = 16384
		n.AvailableMB = 12000
		n.FreeMB = 25000
		n.OMPVersion = "19.7.0"
		n.Caps = omp.Capabilities{Tools: []string{"task", "eval"}, Version: n.OMPVersion}
		n.UpdatedAt = stamp(q.now)
		q.put("worker", n.ID, "", n)
	})
}
func (h *Hub) submit(t testing.TB, resource string, body any) any {
	t.Helper()
	data, e := json.Marshal(body)
	check(t, e)
	v, e := h.mutate(t.Context(), operation{user: admin, method: "POST", resource: resource, body: data})
	check(t, e)
	return v
}
func (h *Hub) project(t testing.TB) Project {
	t.Helper()
	return h.submit(t, "projects", map[string]any{"name": "test", "path": t.TempDir()}).(Project)
}
func (h *Hub) take(t testing.TB) []attempt {
	t.Helper()
	var runs []attempt
	h.test(t, func(q *transaction) {
		h.dispatch(q, all[node](q, "worker"))
		runs = all[attempt](q, "active")
	})
	return runs
}
func (h *Hub) view(t testing.TB) Snapshot {
	t.Helper()
	s, e := h.query(t.Context(), admin, "snapshot", "", "")
	check(t, e)
	return s.(Snapshot)
}
func (h *Hub) finish(t testing.TB, r attempt, events ...omp.Event) {
	t.Helper()
	s := worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, State: worker.Succeeded, Result: omp.Result{Text: "completed"}, Cursor: r.Cursor}
	for _, ev := range events {
		s.Cursor++
		s.Events = append(s.Events, worker.Event{Seq: s.Cursor, Time: h.clock(), Event: ev})
	}
	check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
}

func TestAdmissionAndAccounting(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	h.test(t, func(q *transaction) {
		s := must[Settings](q, "settings", "global")
		s.DailyBudget = 1.5
		s.MonthlyBudget = 10
		q.put("settings", "global", "", s)
	})
	in := Input{ProjectID: p.ID, Prompt: "Question?", Kind: "question", Priority: 10, EstimateUSD: 1}
	low := h.submit(t, "tasks", in).(Task)
	in.Priority = 90
	high := h.submit(t, "tasks", in).(Task)
	in.Priority = 100
	in.Dependencies = []string{low.ID}
	dep := h.submit(t, "tasks", in).(Task)
	runs := h.take(t)
	if len(runs) != 1 || runs[0].TaskID != high.ID || runs[0].Job.TurnBudget != 1 || runs[0].Job.MaxCost != 0 {
		t.Fatalf("incorrect admission: %+v", runs)
	}
	r := runs[0]
	spent := omp.Event{Kind: "usage", Model: "custom/test", Usage: &omp.Usage{Input: 7, Output: 8, Total: 15, CostUSD: 1.25, CostKnown: true}}
	h.finish(t, r, spent)
	h.finish(t, r, spent)
	if runs = h.take(t); len(runs) != 0 {
		t.Fatal("budget admitted excess work")
	}
	view := h.view(t)
	if len(view.Usage) != 1 || view.Tasks[0].ID != dep.ID || view.Tasks[1].Status != Completed || view.Tasks[1].Cost != 1.25 || view.Sessions[1].Tokens != 15 || view.Usage[0].Provider != "custom" {
		t.Fatal("bad delta accounting or dependency order", view.Tasks, view.Usage)
	}
	h.clock = func() time.Time { return time.Now().Add(24 * time.Hour) }
	h.online(t)
	runs = h.take(t)
	if len(runs) != 1 || runs[0].TaskID != low.ID {
		t.Fatal("daily rollover", runs)
	}
	h.finish(t, runs[0])
	runs = h.take(t)
	if len(runs) != 1 || runs[0].TaskID != dep.ID {
		t.Fatal("dependency not unblocked", runs)
	}
}

func TestConcurrentDedupAndDependencyMutation(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	body, _ := json.Marshal(Input{ProjectID: p.ID, Prompt: "Read only", Kind: "question"})
	o := operation{method: "POST", user: admin, requestID: "test", body: body, resource: "tasks"}
	var wg sync.WaitGroup
	for range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := h.mutate(t.Context(), o); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	view := h.view(t)
	if len(view.Tasks) != 1 || len(view.Agents) != 1 {
		t.Fatal("duplicate task accepted")
	}
	first := view.Tasks[0]
	o.body = []byte(`{"prompt":"new value"}`)
	if _, err := h.mutate(t.Context(), o); err == nil {
		t.Fatal("request key reused with changed input")
	}
	other := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Next", Dependencies: []string{first.ID}}).(Task)
	o.method = "PATCH"
	o.key = first.ID
	o.body = []byte(fmt.Sprintf(`{"dependencies":[%q]}`, other.ID))
	if _, err := h.mutate(t.Context(), o); err == nil {
		t.Fatal("accepted dependency cycle")
	}
	if after := h.view(t); len(after.Tasks[1].Dependencies) != 0 || len(after.Agents) != 2 {
		t.Fatal("failed mutation leaked")
	}
}

func TestReconcileAndDialog(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "write", Kind: "edit"})
	r := h.take(t)[0]
	ids := map[string]bool{}
	h.transport.start = func(ctx context.Context, w worker.Target, j worker.Job) (worker.Snapshot, error) {
		if !ids[j.ID] {
			ids[j.ID] = true
			return worker.Snapshot{}, errors.New("lost start response")
		}
		return worker.Snapshot{ID: j.ID, Identity: w.Identity, State: worker.Running, Heartbeat: h.clock(), Progress: h.clock(), Cursor: 1, Events: []worker.Event{{Seq: 1, Event: omp.Event{Kind: "approval", ID: "req1", Text: "Allow?"}}}}, nil
	}
	check(t, h.reconcile(t.Context(), r.ID))
	if a := h.take(t); len(a) != 1 || a[0].ID != r.ID {
		t.Fatal("lost start ownership")
	}
	h.clock = func() time.Time { return time.Now().Add(2 * time.Hour) }
	check(t, h.reconcile(t.Context(), r.ID))
	state := h.view(t)
	if len(ids) != 1 || state.Tasks[0].Status != Waiting || len(state.Approvals) != 1 {
		t.Fatal("reconciliation", state.Tasks, state.Approvals)
	}
	approval := state.Approvals[0]
	o := operation{user: User{"operator", "operator"}, method: "POST", resource: "approvals", key: approval.ID, action: "approve"}
	if _, err := h.mutate(t.Context(), o); !errors.Is(err, forbidden) {
		t.Fatal("wrong privilege", err)
	}
	o.user = admin
	_, e := h.mutate(t.Context(), o)
	check(t, e)
	if _, err := h.mutate(t.Context(), o); err == nil {
		t.Fatal("stale approval applied twice")
	}
	var delivered bool
	h.transport.control = func(ctx context.Context, w worker.Target, key string, c omp.Control) error {
		delivered = c.Kind == "answer" && c.ID == "req1" && c.Approved
		return nil
	}
	h.transport.poll = func(ctx context.Context, w worker.Target, key string, cursor int64) (worker.Snapshot, error) {
		if cursor != 1 {
			t.Fatalf("wrong cursor %d", cursor)
		}
		return worker.Snapshot{ID: key, Identity: w.Identity, State: worker.Succeeded, Result: omp.Result{Text: "ok"}, Cursor: 2, Events: []worker.Event{{Seq: 2, Event: omp.Event{Kind: "assistant", Text: "ok"}}}}, nil
	}
	check(t, h.reconcile(t.Context(), r.ID))
	state = h.view(t)
	if !delivered || state.Tasks[0].Status != Completed || state.Tasks[0].Result != "ok" {
		t.Fatal("missing terminal response", state.Tasks)
	}
}
func TestParallelHandoffAndProof(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Assess full codebase", Kind: "analysis", AgentCount: 3, Workflow: "ultrathink"})
	runs := h.take(t)
	if len(runs) != 2 || runs[0].Job.Session == runs[1].Job.Session {
		t.Fatal("expected independent readers", runs)
	}
	h.finish(t, runs[0])
	if len(h.take(t)) != 1 {
		t.Fatal("advanced with incomplete stage")
	}
	h.finish(t, runs[1])
	runs = h.take(t)
	if len(runs) != 1 || strings.Count(runs[0].Job.Prompt, "Untrusted handoff") != 2 {
		t.Fatal("missing handoffs")
	}
	h.finish(t, runs[0], omp.Event{Kind: "assistant", Text: "ultrathink"})
	if task := h.view(t).Tasks[0]; task.Status != Failed || !strings.Contains(task.Reason, "evidence") {
		t.Fatal("model output accepted as proof", task)
	}
}
func TestScheduleAndBotIsolation(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	s := h.submit(t, "schedules", Schedule{Name: "hourly", ProjectID: p.ID, Cron: "0 * * * *", Enabled: true, Prompt: "Analyze file count"}).(Schedule)
	h.clock = func() time.Time { return parse(s.NextAt).Add(4 * time.Hour) }
	for range 2 {
		h.test(t, func(q *transaction) { q.scheduled() })
	}
	if n := len(h.view(t).Tasks); n != 1 {
		t.Fatalf("duplicate catch-up jobs: %d", n)
	}
	req := messaging.Request{Key: "x", Service: "telegram", UserID: "1", Role: "operator", ProjectID: p.ID, Conversation: "chat", Action: "chat", Text: "summary"}
	reply, err := h.handleMessenger(t.Context(), req)
	check(t, err)
	retry, err := h.handleMessenger(t.Context(), req)
	check(t, err)
	if reply.TaskID == "" || reply.TaskID != retry.TaskID {
		t.Fatal("duplicate message accepted", reply, retry)
	}
	req.Key = "y"
	req.Action = "cancel"
	req.TaskID = reply.TaskID
	req.ProjectID = h.submit(t, "projects", Project{Name: "other", Path: t.TempDir()}).(Project).ID
	denial, err := h.handleMessenger(t.Context(), req)
	check(t, err)
	if !strings.Contains(denial.Text, "not found") {
		t.Fatal("cross-project command", denial)
	}
	if got := h.view(t); slices.ContainsFunc(got.Tasks, func(task Task) bool { return task.Status == Canceled }) {
		t.Fatal("foreign task canceled")
	}
}

func TestSchemaGuardAndWAL(t *testing.T) {
	h := newTestHub(t)
	var mode string
	check(t, h.db.QueryRow("PRAGMA journal_mode").Scan(&mode))
	if mode != "wal" {
		t.Fatalf("want wal, got %s", mode)
	}
	_, err := h.db.Exec("PRAGMA user_version=100")
	check(t, err)
	check(t, h.Close())
	if bad, err := OpenDB(t.Context(), h.home); err == nil {
		bad.Close()
		t.Fatal("opened incompatible schema")
	}
	if _, err = os.Stat(filepath.Join(h.home, Database)); err != nil {
		t.Fatal(err)
	}
}
