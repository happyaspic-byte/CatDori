package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func TestAttemptHistory(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "app", Path: t.TempDir(), Worktree: true, Test: []string{"make", "check"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "edit", Prompt: "private-request-body"}).(Task)
	query := func() []map[string]any {
		t.Helper()
		v, err := h.query(t.Context(), User{"observe", "viewer"}, "tasks", task.ID, "attempts")
		check(t, err)
		data, err := json.Marshal(v)
		check(t, err)
		for _, s := range []string{"private-request-body", "local-test", p.Path, "sample-value", "\"Job\"", "\"Target\""} {
			if strings.Contains(string(data), s) {
				t.Fatalf("unexpected private field %s", s)
			}
		}
		var rows []map[string]any
		check(t, json.Unmarshal(data, &rows))
		if rows == nil {
			t.Fatal("expected a list")
		}
		return rows
	}
	if len(query()) != 0 {
		t.Fatal("unexpected history before dispatch")
	}
	r := h.take(t)[0]
	tick := h.clock().Add(-time.Second)
	s := worker.Snapshot{ID: r.ID, Identity: r.Target.Identity, Stage: "verify", State: worker.Running, Heartbeat: tick, Progress: tick, Cursor: 1, Events: []worker.Event{{Seq: 1, Time: tick, Event: omp.Event{Kind: "state", State: &omp.State{Model: "local/runner"}}}}}
	check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
	rows := query()
	if len(rows) != 1 || rows[0]["stage"] != "verify" || rows[0]["heartbeat"] != stamp(tick) || rows[0]["model"] != "local/runner" || rows[0]["finished_at"] != "" || rows[0]["attempt_number"] != 1.0 {
		t.Fatalf("unexpected active state %v", rows)
	}
	s.State = worker.Failed
	s.SHA = strings.Repeat("e", 40)
	s.Test = proof(s.SHA)
	s.Test.Passed = false
	s.Test.ExitCode = 2
	s.Error = "make check failed, password=sample-value"
	s.Events = nil
	r.Cursor = 1
	check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
	rows = query()
	if len(rows) != 1 || rows[0]["sha"] != s.SHA || rows[0]["finished_at"] == "" || rows[0]["state"] != "failed" || rows[0]["test"].(map[string]any)["exit_code"] != 2.0 || rows[0]["model"] != "local/runner" {
		t.Fatalf("missing terminal evidence %v", rows)
	}
	_, err := h.mutate(t.Context(), operation{user: admin, method: "POST", resource: "tasks", key: task.ID, action: "retry"})
	check(t, err)
	next := h.take(t)[0]
	rows = query()
	if len(rows) != 2 || rows[0]["id"] != r.ID || rows[1]["id"] != next.ID || rows[1]["attempt_number"] != 2.0 || rows[0]["state"] != "failed" {
		t.Fatal(rows)
	}
	if _, err = h.query(t.Context(), admin, "tasks", "absent", "attempts"); err == nil {
		t.Fatal("unknown task did not return an error")
	}
}
