package hub

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func TestFailureHistoryAndRetryMetering(t *testing.T) {
	h := newTestHub(t)
	now := time.Now()
	h.clock = func() time.Time { return now }
	p := h.project(t)
	h.online(t)
	v := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "inspect", MaxRetries: 1}).(Task)
	usage := omp.Usage{Total: 9, Input: 4, Output: 5, Reasoning: 2, CostUSD: 0.01, CostKnown: true}
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Error: "HTTP 503 secret=private-test", Result: omp.Result{Usage: usage}})
	getLessons := func() []Lesson {
		t.Helper()
		value, err := h.query(t.Context(), admin, "projects", p.ID, "lessons")
		check(t, err)
		return value.([]Lesson)
	}
	items := getLessons()
	if len(items) != 1 || items[0].Class != "provider" || items[0].ResolvedAt != "" || strings.Contains(items[0].Reason, "private-test") {
		t.Fatal(items)
	}
	if got := h.take(t); len(got) != 0 {
		t.Fatal("skipped backoff")
	}
	now = now.Add(12 * time.Second)
	h.job(t, "run", worker.Snapshot{Result: omp.Result{Text: "done", Usage: usage}})
	items = getLessons()
	if items[0].Occurrence != 1 || items[0].ResolvedAt == "" || !strings.Contains(items[0].Resolution, "attempt") {
		t.Fatal(items)
	}
	view := h.view(t)
	if len(view.Usage) != 2 || view.Usage[0].Total != 9 || view.Usage[0].Reasoning != 2 || view.Usage[0].AttemptNumber != 2 || view.Usage[1].AttemptNumber != 1 || view.Sessions[0].Tokens != 18 || view.Tasks[0].Cost != .02 {
		t.Fatal(view.Usage)
	}
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "inspect again", MaxRetries: 0}).(Task)
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Error: "HTTP 503"})
	items = getLessons()
	if len(items) != 2 || items[0].Occurrence != 2 || items[0].TaskID != task.ID || items[1].TaskID != v.ID {
		t.Fatal(items)
	}
	note := map[string]string{"id": items[0].ID, "note": "Fixed provider config, token=keep-private"}
	data, err := json.Marshal(note)
	check(t, err)
	op := operation{user: User{"viewer", "viewer"}, resource: "projects", key: p.ID, action: "lessons", method: "POST", body: data}
	if _, err = h.mutate(t.Context(), op); err == nil {
		t.Fatal("viewer wrote lesson")
	}
	op.user = User{"operator", "operator"}
	op.key = h.submit(t, "projects", Project{Name: "other", Path: t.TempDir()}).(Project).ID
	if _, err = h.mutate(t.Context(), op); err == nil {
		t.Fatal("wrong project resolved lesson")
	}
	op.key = p.ID
	_, err = h.mutate(t.Context(), op)
	check(t, err)
	if _, err = h.mutate(t.Context(), op); err == nil {
		t.Fatal("resolution overwritten")
	}
	items = getLessons()
	if items[0].ResolvedAt == "" || strings.Contains(items[0].Resolution, "keep-private") || !strings.Contains(items[0].Resolution, "Fixed provider") {
		t.Fatal(items)
	}
	if h.view(t).Tasks[0].Status != Failed {
		t.Fatal("lesson notes must not unblock failed work")
	}
}
