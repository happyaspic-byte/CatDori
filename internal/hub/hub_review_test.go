package hub

import (
	"context"
	"errors"
	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
	"net/http"
	"strings"
	"testing"
	"time"
)

func mergedReviewFixture(t *testing.T) (*Hub, Project, Task, *ghSim) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "demo", Path: t.TempDir(), Repo: "example/test", Base: "main", Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: true, RequiredChecks: []string{"verify"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Change file", Kind: "edit"}).(Task)
	g := &ghSim{taskID: task.ID, head: strings.Repeat("1", 40), base: strings.Repeat("2", 40), merge: strings.Repeat("3", 40)}
	h.github = gitops.GitHub{Token: "simulated", Transport: g}
	h.job(t, "run", worker.Snapshot{SHA: g.head, Test: proof(g.head), Worktree: gitops.Worktree{Base: g.base, SHA: g.head, Branch: "catdori/" + task.ID}})
	h.job(t, "review", worker.Snapshot{SHA: g.head, Result: omp.Result{Text: "CATDORI_APPROVE " + g.head}})
	h.job(t, "push", worker.Snapshot{SHA: g.head})
	check(t, h.syncPull(t.Context(), task.ID))
	g.pass = true
	check(t, h.syncPull(t.Context(), task.ID))
	check(t, h.syncPull(t.Context(), task.ID))
	return h, p, task, g
}

func TestQAResumePostmerge(t *testing.T) {
	h, _, task, _ := mergedReviewFixture(t)
	run := h.take(t)[0]
	if run.Job.Mode != "regression" {
		t.Fatal(run.Job.Mode)
	}
	check(t, h.change(t, "POST", "tasks", task.ID, "pause", nil))
	h.job(t, "regression", worker.Snapshot{State: worker.Canceled})
	check(t, h.change(t, "POST", "tasks", task.ID, "resume", nil))
}

func TestQARollbackDependency(t *testing.T) {
	h, p, task, g := mergedReviewFixture(t)
	dep := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Publish build", Kind: "edit", Dependencies: []string{task.ID}}).(Task)
	h.job(t, "regression", worker.Snapshot{State: worker.Failed, SHA: g.merge, Error: "tests failed"})
	check(t, h.change(t, "POST", "tasks", task.ID, "rollback", nil))
	sha := strings.Repeat("4", 40)
	h.job(t, "rollback", worker.Snapshot{SHA: sha, Test: proof(sha), Worktree: gitops.Worktree{Branch: "catdori/rollback"}})
	if runs := h.take(t); len(runs) != 0 && runs[0].TaskID == dep.ID {
		t.Fatalf("dependent task admitted after failed regression and only a local revert. Parent status %v, result %v", h.view(t).Tasks[1].Status, h.view(t).Tasks[1].Result)
	}
}
func TestQAModelSelection(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "local", Path: t.TempDir(), Paths: map[string]string{"remote": "demo"}}).(Project)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Caps.Models = []omp.Model{{Provider: "local", ID: "local"}}
		n.Weight = 100
		q.put("worker", "local", "", n)
		n.Name, n.ID, n.Host, n.Root, n.Identity, n.Weight = "remote", "remote", "builder", "/work", "remote-test", 1
		n.Caps.Models = []omp.Model{{Provider: "remote", ID: "requested"}}
		q.put("worker", "remote", "", n)
	})
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "What does this file do?", Kind: "question", Model: "remote/requested"})
	runs := h.take(t)
	if len(runs) != 1 || runs[0].WorkerID != "remote" {
		t.Fatalf("only remote offers remote/requested yet assigned to %s", runs[0].WorkerID)
	}
}
func TestQAPriorityEdit(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "local", Path: t.TempDir(), Worktree: true}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "implement feature", Kind: "development", Priority: 1}).(Task)
	check(t, h.change(t, "PATCH", "tasks", task.ID, "", map[string]int{"priority": 2}))
	after := h.view(t).Tasks[0]
	if after.AgentCount != task.AgentCount {
		t.Fatalf("priority-only edit changed plan from %d agents to %d", task.AgentCount, after.AgentCount)
	}
}

func TestQAProviderCode(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	check(t, h.change(t, "PATCH", "settings", "", "", map[string]any{"roles": map[string]any{"lead": map[string]any{"model": "p/m", "failover": []string{"p/next"}}}}))
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "What is this?", Kind: "question", MaxRetries: 1}).(Task)
	h.job(t, "run", worker.Snapshot{State: worker.Failed, Error: "OMP http_429: Provider request failed", Result: omp.Result{Retryable: true, Code: "http_429"}})
	h.test(t, func(q *transaction) {
		a := children[planStep](q, "agent", task.ID)[0]
		if a.Model != "p/next" || a.Next.Sub(q.now) < 29*time.Second {
			t.Fatalf("expected failover and >=30s, actual model=%s delay=%v", a.Model, a.Next.Sub(q.now))
		}
	})
}

type qaTransient struct {
	g     *ghSim
	reads int
}

func (q *qaTransient) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasSuffix(r.URL.Path, "/compare/"+q.g.base+"..."+q.g.head) {
		q.reads++
		if q.reads == 1 {
			return nil, http.ErrHandlerTimeout
		}
	}
	return q.g.RoundTrip(r)
}
func TestQAMergePreflight(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "demo", Path: t.TempDir(), Repo: "example/test", Base: "main", Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: true, RequiredChecks: []string{"verify"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Change file", Kind: "edit"}).(Task)
	g := &ghSim{taskID: task.ID, head: strings.Repeat("1", 40), base: strings.Repeat("2", 40), merge: strings.Repeat("3", 40)}
	q := &qaTransient{g: g}
	h.github = gitops.GitHub{Token: "simulated", Transport: q}
	h.job(t, "run", worker.Snapshot{SHA: g.head, Test: proof(g.head), Worktree: gitops.Worktree{Base: g.base, SHA: g.head, Branch: "catdori/" + task.ID}})
	h.job(t, "review", worker.Snapshot{SHA: g.head, Result: omp.Result{Text: "CATDORI_APPROVE " + g.head}})
	h.job(t, "push", worker.Snapshot{SHA: g.head})
	check(t, h.syncPull(t.Context(), task.ID))
	g.pass = true
	for range 4 {
		check(t, h.syncPull(t.Context(), task.ID))
	}
	if g.merges != 1 {
		t.Fatalf("transient GET aborted all future writes, reads=%d merges=%d reason=%s", q.reads, g.merges, h.view(t).Tasks[0].Reason)
	}
}

func TestQASuperPlan(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "local", Path: t.TempDir(), Worktree: true, Test: []string{"make", "check"}}).(Project)
	h.test(t, func(q *transaction) {
		n := must[node](q, "worker", "local")
		n.Caps.Superkit = true
		q.put("worker", "local", "", n)
		s := must[Settings](q, "settings", "global")
		s.Superkit = true
		q.put("settings", "global", "", s)
	})
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Plan the change, return your plan as text.", Kind: "analysis", Workflow: "super-plan"}).(Task)
	sha := strings.Repeat("a", 40)
	h.job(t, "run", worker.Snapshot{SHA: sha, Test: proof(sha), Worktree: gitops.Worktree{Base: sha, SHA: sha, Branch: "catdori/" + task.ID}, Result: omp.Result{Text: "Plan follows ...", Workflows: []string{"super-plan", "super", "ultrathink"}}})
	got := h.view(t).Tasks[0]
	if got.Status == Failed {
		t.Fatal("plan-only successful turn failed with", got.Reason)
	}
}
func TestQAThreadFollow(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Implement feature", Kind: "development", AgentCount: 2}).(Task)
	h.job(t, "run", worker.Snapshot{Result: omp.Result{Text: "Ready."}})
	r := h.take(t)[0]
	if r.Job.ReadOnly {
		t.Fatal("missing writer")
	}
	req := messaging.Request{Key: "x", Service: "telegram", UserID: "1", Role: "operator", ProjectID: p.ID, TaskID: task.ID, Conversation: "chat", Action: "chat", Text: "Include tests."}
	reply, err := h.handleMessenger(t.Context(), req)
	check(t, err)
	if reply.TaskID != task.ID {
		t.Fatalf("thread follow-up rejected despite active principal, %v", reply)
	}
}
func TestQAAckStarvation(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	h.test(t, func(q *transaction) {
		for range 16 {
			a := attempt{ID: id(), Target: worker.Target{Identity: "offline"}}
			q.put("ack", a.ID, "", a)
		}
		q.put("ack", "healthy", "", attempt{ID: "healthy", Target: worker.Target{Identity: "healthy"}})
	})
	h.transport.ack = func(ctx context.Context, t worker.Target, s string, n int64) error {
		if t.Identity == "offline" {
			return errors.New("disconnected")
		}
		return nil
	}
	for range 5 {
		check(t, h.duty(t.Context()))
		h.wg.Wait()
	}
	h.test(t, func(q *transaction) {
		if _, ok := get[attempt](q, "ack", "healthy"); ok {
			t.Fatal("16 disconnected ACKs block healthy workers indefinitely")
		}
	})
}
