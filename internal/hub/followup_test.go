package hub

import (
	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
	"strings"
	"testing"
)

func TestQAManualMergePendingChecks(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "demo", Path: t.TempDir(), Repo: "example/test", Base: "main", Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: false, RequiredChecks: []string{"verify"}}).(Project)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Change file", Kind: "edit"}).(Task)
	g := &ghSim{taskID: task.ID, head: strings.Repeat("1", 40), base: strings.Repeat("2", 40), merge: strings.Repeat("3", 40)}
	h.github = gitops.GitHub{Token: "simulated", Transport: g}
	h.job(t, "run", worker.Snapshot{SHA: g.head, Test: proof(g.head), Worktree: gitops.Worktree{Base: g.base, SHA: g.head, Branch: "catdori/" + task.ID}})
	h.job(t, "review", worker.Snapshot{SHA: g.head, Result: omp.Result{Text: "CATDORI_APPROVE " + g.head}})
	h.job(t, "push", worker.Snapshot{SHA: g.head})
	check(t, h.syncPull(t.Context(), task.ID))
	g.merged = true
	check(t, h.syncPull(t.Context(), task.ID))
	if h.view(t).Tasks[0].Status == Queued {
		h.job(t, "regression", worker.Snapshot{SHA: g.merge, Test: proof(g.merge)})
		if h.view(t).Tasks[0].Status == Queued {
			h.job(t, "cleanup", worker.Snapshot{SHA: g.head})
		}
	}
	got := h.view(t)
	if got.Tasks[0].Status != Review || got.Pulls[0].CI != "pending" {
		t.Fatalf("expected review hold while CI is %s", got.Pulls[0].CI)
	}
	g.pass = true
	check(t, h.syncPull(t.Context(), task.ID))
	h.job(t, "cleanup", worker.Snapshot{SHA: g.head})
	if final := h.view(t); final.Tasks[0].Status != Completed || final.Pulls[0].CI != "success" || g.merges != 0 {
		t.Fatal("did not reconcile manual merge after CI passed")
	}
}
func TestQAPlanMissingText(t *testing.T) {
	h := newTestHub(t)
	h.online(t)
	p := h.submit(t, "projects", Project{Name: "local", Path: t.TempDir(), Worktree: true}).(Project)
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
	h.job(t, "run", worker.Snapshot{SHA: sha, Worktree: gitops.Worktree{Base: sha, SHA: sha, Branch: "catdori/" + task.ID}, Result: omp.Result{Text: "", Workflows: []string{"super-plan", "super", "ultrathink"}}})
	if h.view(t).Tasks[0].Status == Queued {
		h.job(t, "cleanup", worker.Snapshot{SHA: sha})
	}
	got := h.view(t).Tasks[0]
	if got.Status == Completed && got.Result == "" {
		t.Fatal("plan-only task completed without a plan, file or commit")
	}
}
func TestQAResumePostmergeThroughCompletion(t *testing.T) {
	h, _, task, g := mergedReviewFixture(t)
	run := h.take(t)[0]
	if run.Job.Mode != "regression" {
		t.Fatal(run.Job.Mode)
	}
	check(t, h.change(t, "POST", "tasks", task.ID, "pause", nil))
	h.job(t, "regression", worker.Snapshot{State: worker.Canceled})
	check(t, h.change(t, "POST", "tasks", task.ID, "resume", nil))
	h.job(t, "regression", worker.Snapshot{SHA: g.merge, Test: proof(g.merge)})
	check(t, h.syncPull(t.Context(), task.ID))
	h.job(t, "cleanup", worker.Snapshot{SHA: g.head})
	if h.view(t).Tasks[0].Status != Completed || g.merges != 1 {
		t.Fatal("post-merge resume failed")
	}
}
func TestQARevertWinsPause(t *testing.T) {
	h, _, task, g := mergedReviewFixture(t)
	h.job(t, "regression", worker.Snapshot{State: worker.Failed, SHA: g.merge, Error: "tests failed"})
	check(t, h.change(t, "POST", "tasks", task.ID, "rollback", nil))
	r := h.take(t)[0]
	if r.Job.Mode != "rollback" {
		t.Fatal(r.Job.Mode)
	}
	check(t, h.change(t, "POST", "tasks", task.ID, "pause", nil))
	sha := strings.Repeat("4", 40)
	h.job(t, "rollback", worker.Snapshot{SHA: sha, Test: proof(sha), Worktree: gitops.Worktree{Branch: "catdori/rollback"}})
	if got := h.view(t).Tasks[0]; got.Status == Paused {
		check(t, h.change(t, "POST", "tasks", task.ID, "resume", nil))
	}
	if got := h.view(t).Tasks[0]; got.Status != Failed || !strings.Contains(got.Result, "prepared locally") {
		t.Fatal(got.Status, got.Result)
	}
}
