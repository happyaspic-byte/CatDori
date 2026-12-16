package hub

import (
	"context"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
	"strings"
	"testing"
	"time"
)

func TestQAResumeExistingChatRetry(t *testing.T) {
	h := newTestHub(t)
	now := time.Now()
	h.clock = func() time.Time { return now }
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "local", Path: t.TempDir(), Paths: map[string]string{"remote": "demo"}}).(Project)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Name, n.ID, n.Host, n.Root, n.Identity, n.Weight = "remote", "remote", "builder", "/work", "remote-test", 1
		q.put("worker", "remote", "", n)
	})
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Remember this code word: green", Kind: "question", MaxRetries: 1})
	first := h.take(t)[0]
	h.finish(t, first, omp.Event{Kind: "assistant", Text: "I will remember."})
	check(t, h.change(t, "POST", "sessions", first.Job.Session, "message", map[string]string{"text": "Which word was it?"}))
	follow := h.take(t)[0]
	if first.WorkerID != follow.WorkerID || !follow.Job.RequireHistory || first.Job.RequireHistory {
		t.Fatalf("follow not on original host")
	}
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Error: "OMP http_503: Provider request failed", Result: omp.Result{Retryable: true, Code: "http_503"}})
	now = now.Add(15 * time.Second)
	retry := h.take(t)[0]
	if first.WorkerID != retry.WorkerID || !retry.Job.RequireHistory {
		t.Fatalf("previous turn on %s, retry of same conversation on %s with no stored context and no prior messages in request: %q", first.WorkerID, retry.WorkerID, retry.Job.Prompt)
	}
}

func TestQASteerReceiptRace(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "What is the status?", Kind: "question"})
	run := h.take(t)[0]
	h.transport.start = func(ctx context.Context, w worker.Target, j worker.Job) (worker.Snapshot, error) {
		check(t, h.change(t, "POST", "sessions", run.Job.Session, "message", map[string]string{"text": "Please also check tests."}))
		return worker.Snapshot{State: worker.Succeeded, ID: j.ID, Identity: w.Identity, Result: omp.Result{Text: "Ready."}}, nil
	}
	check(t, h.reconcile(t.Context(), run.ID))
	h.test(t, func(q *transaction) {
		got := must[Task](q, "task", run.TaskID)
		for _, l := range all[Log](q, "log") {
			if strings.Contains(l.Event, "control.") {
				return
			}
		}
		if got.Status == Completed && len(children[command](q, "command", run.ID)) == 0 {
			t.Fatal("accepted follow-up was neither sent nor preserved nor marked undelivered")
		}
	})
}
