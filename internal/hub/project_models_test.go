package hub

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func catalog(t *testing.T, h *Hub, ids ...string) {
	t.Helper()
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Caps.Models = nil
		for _, key := range ids {
			provider, id, _ := strings.Cut(key, "/")
			n.Caps.Models = append(n.Caps.Models, omp.Model{Provider: provider, ID: id})
		}
		q.put("worker", n.ID, "", n)
	})
}

func TestProjectModelPool(t *testing.T) {
	h, _ := reviewClock(t)
	const first, second, foreign = "one/a", "router/vendor/b", "other/a"
	catalog(t, h, foreign, second, first)
	p := h.project(t)
	set := func(ids ...string) error {
		return h.change(t, "PATCH", "projects", p.ID, "", map[string]any{"allowed_models": ids})
	}
	for _, bad := range []string{"", "auto", "@role", "@a/b", "one/", "/a", "one/*", "one/a,two/b", "one/a b"} {
		if set(bad) == nil {
			t.Fatalf("accepted model %q", bad)
		}
	}
	check(t, set(first, second, first))
	reviewPolicy(t, h, map[string]routing.Role{"researcher": {Model: foreign, Failover: []string{foreign, "@default"}}})
	in := Input{ProjectID: p.ID, Prompt: "Map dependencies", Kind: "analysis", AgentCount: 3}
	h.submit(t, "tasks", in)
	runs := h.take(t)
	if len(runs) != 2 || runs[0].Job.Model != first || runs[1].Job.Model != second {
		t.Fatalf("unexpected parallel allocation: %+v", runs)
	}
	v := h.view(t)
	for i, run := range runs {
		if v.Agents[i].Model != run.Job.Model || !slices.Equal(v.Agents[i].Failover, []string{runs[1-i].Job.Model}) {
			t.Fatalf("incorrect effective model or fallback: %+v", v.Agents[i])
		}
		if err := h.change(t, "PATCH", "sessions", run.Job.Session, "", map[string]string{"model": foreign}); err == nil {
			t.Fatal("out-of-pool live switch accepted")
		}
		h.finish(t, run)
	}
	if lead := h.take(t)[0]; lead.Job.Model != first {
		t.Fatal("lead escaped the project pool", lead)
	}
}

func TestProjectModelWaitAndRetry(t *testing.T) {
	h, now := reviewClock(t)
	p := h.submit(t, "projects", map[string]any{"name": "one", "path": t.TempDir(), "allowed_models": []string{"p/a", "p/b"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "Which files?", MaxRetries: 1}).(Task)
	for _, ids := range [][]string{nil, {"other/a"}} {
		catalog(t, h, ids...)
		if len(h.take(t)) != 0 || !strings.Contains(h.view(t).Tasks[0].Reason, "project model") {
			t.Fatal("missing project model must block visibly", h.view(t).Tasks[0])
		}
	}
	catalog(t, h, "p/b", "other/a")
	run := h.take(t)[0]
	if run.Job.Model != "p/b" || run.TaskID != task.ID || h.view(t).Sessions[0].Model != "p/b" {
		t.Fatal("missing or incorrect automatic selection")
	}
	catalog(t, h, "p/a", "p/b")
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_429", Retryable: true}})
	*now = now.Add(31 * time.Second)
	if next := h.take(t)[0]; next.Job.Model != "p/a" || next.Job.Session != run.Job.Session {
		t.Fatal("retry did not choose allowed alternative", next)
	}
}

func TestProjectModelOverrides(t *testing.T) {
	h, _ := reviewClock(t)
	catalog(t, h, "p/a", "p/b", "p/c")
	p := h.project(t)
	check(t, h.change(t, "PATCH", "projects", p.ID, "", map[string]any{"allowed_models": []string{"p/a", "p/b"}}))
	reviewPolicy(t, h, map[string]routing.Role{"lead": {Model: "p/b", Failover: []string{"p/c", "p/a"}}})
	in := Input{ProjectID: p.ID, Kind: "question", Prompt: "What?", Model: "p/c"}
	if h.change(t, "POST", "tasks", "", "", in) == nil {
		t.Fatal("disallowed manual task")
	}
	in.Model = "p/a"
	task := h.submit(t, "tasks", in).(Task)
	sid := h.view(t).Sessions[0].ID
	for _, r := range []struct{ resource, id string }{{"tasks", task.ID}, {"sessions", sid}} {
		if h.change(t, "PATCH", r.resource, r.id, "", map[string]string{"model": "p/c"}) == nil {
			t.Fatal("disallowed manual edit", r)
		}
	}
	check(t, h.change(t, "PATCH", "tasks", task.ID, "", map[string]string{"model": ""}))
	a := h.take(t)[0]
	if a.Job.Model != "p/b" {
		t.Fatal("allowed role preference ignored", a)
	}
	if h.change(t, "POST", "sessions", sid, "compact", nil) == nil {
		t.Fatal("unscoped compaction should not be queued")
	}
	check(t, h.change(t, "POST", "sessions", sid, "state", nil))
	h.finish(t, a)
	check(t, h.change(t, "PATCH", "projects", p.ID, "", map[string]any{"allowed_models": []string{}}))
	if h.change(t, "POST", "sessions", sid, "message", map[string]string{"text": "again"}) == nil {
		t.Fatal("reopened old session across policy change")
	}
	in.Model = "p/c"
	h.submit(t, "tasks", in)
	if r := h.take(t)[0]; r.Job.Model != "p/c" {
		t.Fatal("clearing model restriction did not restore normal selection")
	}
}

func TestProjectModelRetryWithoutAvailableAlternative(t *testing.T) {
	h, now := reviewClock(t)
	catalog(t, h, "p/a", "p/outside")
	p := h.submit(t, "projects", Project{Name: "limited", Path: t.TempDir(), AllowedModels: []string{"p/a", "p/absent"}}).(Project)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Explain", Kind: "question", MaxRetries: 1})
	r := h.take(t)[0]
	if !slices.Equal(r.Job.AllowedModels, []string{"p/a"}) {
		t.Fatalf("worker scope = %v", r.Job.AllowedModels)
	}
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_503", Retryable: true}})
	*now = now.Add(11 * time.Second)
	next := h.take(t)
	if len(next) != 1 || next[0].Job.Model != "p/a" {
		t.Fatal("the only usable project model should be retried", h.view(t).Agents[0].Model)
	}
}

func TestProjectModelWorkerAndManualSelection(t *testing.T) {
	h, _ := reviewClock(t)
	catalog(t, h, "p/a", "another/b")
	p := h.submit(t, "projects", Project{Name: "mixed", Path: t.TempDir(), Paths: map[string]string{"remote": "app"}, AllowedModels: []string{"p/a", "p/b"}}).(Project)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.ID, n.Name, n.Identity, n.Host, n.Root = "remote", "remote", "test-remote", "builder", "/work"
		n.Caps.Models = []omp.Model{{Provider: "p", ID: "b"}}
		q.put("worker", n.ID, "", n)
	})
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Explain", Kind: "question", Model: "p/b"})
	r := h.take(t)[0]
	if r.WorkerID != "remote" || r.Job.Model != "p/b" || len(h.view(t).Agents[0].Failover) != 0 {
		t.Fatal("explicit model must be pinned to a worker that offers it", r)
	}
	if h.change(t, "PATCH", "sessions", r.Job.Session, "", map[string]string{"model": "p/a"}) == nil {
		t.Fatal("switched to a model outside the live worker's catalog")
	}
}

func TestProjectModelPinOnResume(t *testing.T) {
	for _, tc := range []struct {
		name, resource, field, value, want string
	}{
		{"task pin", "tasks", "model", "p/a", "p/a"},
		{"session pin", "sessions", "model", "p/a", "p/a"},
		{"task effort", "tasks", "thinking", "persistent", "p/b"},
		{"session effort", "sessions", "thinking", "persistent", "p/b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, now := reviewClock(t)
			catalog(t, h, "p/a", "p/b")
			p := h.submit(t, "projects", Project{Name: "pool", Path: t.TempDir(), AllowedModels: []string{"p/a", "p/b"}}).(Project)
			task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Explain the workflow", Kind: "question", MaxRetries: 3}).(Task)
			first := h.take(t)[0]
			if first.Job.Model != "p/a" {
				t.Fatal("unexpected initial model")
			}
			check(t, h.change(t, "POST", "tasks", task.ID, "pause", nil))
			h.job(t, "run", worker.Snapshot{State: worker.Canceled})
			key := task.ID
			if tc.resource == "sessions" {
				key = first.Job.Session
			}
			check(t, h.change(t, "PATCH", tc.resource, key, "", map[string]string{tc.field: tc.value}))
			check(t, h.change(t, "POST", "tasks", task.ID, "resume", nil))
			h.job(t, "run", worker.Snapshot{State: worker.Failed, Result: omp.Result{Code: "http_429", Retryable: true}})
			*now = now.Add(90 * time.Second)
			h.online(t)
			catalog(t, h, "p/a", "p/b")
			next := h.take(t)
			if len(next) != 1 || next[0].Job.Model != tc.want {
				t.Fatal("wrong retry selection", h.view(t).Agents)
			}
		})
	}
}

func TestProjectModelFollowUpKeepsWorkerAndEffort(t *testing.T) {
	h, _ := reviewClock(t)
	catalog(t, h, "p/a", "p/b")
	p := h.submit(t, "projects", Project{Name: "pool", Path: t.TempDir(), AllowedModels: []string{"p/a", "p/b", "p/other"}}).(Project)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Explain the workflow", Kind: "question", Thinking: "persistent"})
	first := h.take(t)[0]
	sid := first.Job.Session
	h.finish(t, first, omp.Event{Kind: "state", State: &omp.State{Model: "p/a", SessionID: sid, Thinking: "medium"}})
	if err := h.change(t, "PATCH", "sessions", sid, "", map[string]string{"model": "p/other"}); err == nil {
		t.Fatal("accepted a model unavailable on the pinned worker")
	}
	check(t, h.change(t, "PATCH", "sessions", sid, "", map[string]string{"model": "p/b"}))
	check(t, h.change(t, "POST", "sessions", sid, "message", map[string]string{"text": "Double check that."}))
	next := h.take(t)
	if len(next) != 1 || next[0].WorkerID != first.WorkerID || next[0].Job.Model != "p/b" || next[0].Job.Thinking != "persistent" {
		t.Fatal("model-only edit discarded the original request", h.view(t).Agents)
	}
}
