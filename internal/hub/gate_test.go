package hub

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

type ghSim struct {
	taskID, head, base, merge string
	published, merged         bool
	pass                      bool
	merges                    int
}

func (g *ghSim) RoundTrip(r *http.Request) (*http.Response, error) {
	repo := "example/test"
	branch := "catdori/" + g.taskID
	type data map[string]any
	ref := func(name, sha string) data { return data{"repo": data{"full_name": repo}, "ref": name, "sha": sha} }
	pr := data{"number": 1, "title": "Task", "state": "open", "merged": g.merged, "draft": false, "mergeable": true, "mergeable_state": "clean", "base": ref("main", g.base), "head": ref(branch, g.head)}
	if g.merged {
		pr["state"] = "closed"
		pr["merge_commit_sha"] = g.merge
	}
	path := strings.TrimPrefix(r.URL.Path, "/repos/"+repo)
	var v any
	switch {
	case path == "/pulls/1":
		v = pr
	case path == "/pulls" && r.Method == "POST":
		g.published = true
		v = pr
	case path == "/pulls":
		rows := []any{}
		if g.published {
			rows = append(rows, pr)
		}
		v = rows
	case path == "/git/ref/heads/"+branch:
		v = data{"ref": "refs/heads/" + branch, "object": data{"type": "commit", "sha": g.head}}
	case path == "/pulls/1/reviews":
		v = []any{}
	case path == "/commits/"+g.head+"/check-runs":
		state := "queued"
		if g.pass {
			state = "completed"
		}
		v = data{"total_count": 1, "check_runs": []any{data{"id": 1, "name": "verify", "head_sha": g.head, "status": state, "conclusion": "success"}}}
	case path == "/commits/"+g.head+"/status":
		v = data{"total_count": 0, "sha": g.head, "state": "pending", "statuses": []any{}}
	case path == "/compare/"+g.base+"..."+g.head:
		v = data{"status": "ahead", "behind_by": 0, "merge_base_commit": data{"sha": g.base}}
	case path == "/pulls/1/merge" && r.Method == "PUT":
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["sha"] != g.head || !g.pass {
			return nil, fmt.Errorf("unauthorized merge")
		}
		g.merges++
		g.merged = true
		v = data{"merged": true, "sha": g.merge}
	default:
		return nil, fmt.Errorf("unexpected GitHub route %s", path)
	}
	w := httptest.NewRecorder()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return nil, err
	}
	return w.Result(), nil
}

func proof(sha string) *gitops.TestResult {
	return &gitops.TestResult{SHA: sha, Passed: true, OutputSHA256: strings.Repeat("d", 64), CommandSHA256: instance.Digest("make\x00check")}
}
func (h *Hub) job(t *testing.T, mode string, s worker.Snapshot) {
	t.Helper()
	runs := h.take(t)
	if len(runs) != 1 || runs[0].Job.Mode != mode {
		t.Fatalf("expected %s, got %v; task %+v", mode, runs, h.view(t).Tasks)
	}
	r := runs[0]
	s.ID = r.ID
	s.Identity = r.Target.Identity
	if s.State == "" {
		s.State = worker.Succeeded
	}
	check(t, h.run(t.Context(), func(q *transaction) error { return q.receipt(r, s, true) }))
}
func TestPublicationPipeline(t *testing.T) {
	for _, scenario := range []string{"success", "policyOff", "newCommit", "testMismatch", "reviewFailed", "regressionFailed"} {
		t.Run(scenario, func(t *testing.T) {
			h := newTestHub(t)
			h.online(t)
			p := h.submit(t, "projects", Project{Name: "test", Path: t.TempDir(), Repo: "example/test", Base: "main", Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: scenario != "policyOff", RequiredChecks: []string{"verify"}}).(Project)
			task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "One file change", Kind: "edit"}).(Task)
			g := &ghSim{taskID: task.ID, head: strings.Repeat("1", 40), base: strings.Repeat("2", 40), merge: strings.Repeat("3", 40)}
			h.github = gitops.GitHub{Token: "simulated", Transport: g}
			receipt := worker.Snapshot{SHA: g.head, Test: proof(g.head), Worktree: gitops.Worktree{Base: g.base, SHA: g.head, Branch: "catdori/" + task.ID}}
			if scenario == "testMismatch" {
				receipt.Test.SHA = g.base
			}
			h.job(t, "run", receipt)
			want := func(s string) {
				t.Helper()
				if got := h.view(t).Tasks[0]; got.Status != s {
					t.Fatalf("expected %s, got %s: %s", s, got.Status, got.Reason)
				}
			}
			if scenario == "testMismatch" {
				want(Failed)
				return
			}
			text := "No defects.\nCATDORI_APPROVE " + g.head
			if scenario == "reviewFailed" {
				text = "CATDORI_APPROVE " + g.base
			}
			h.job(t, "review", worker.Snapshot{SHA: g.head, Result: omp.Result{Text: text}})
			if scenario == "reviewFailed" {
				want(Failed)
				return
			}
			h.job(t, "push", worker.Snapshot{SHA: g.head})
			want(Review)
			check(t, h.syncPull(t.Context(), task.ID))
			if !g.published || g.merges != 0 {
				t.Fatal("PR not reconciled or pending CI bypassed")
			}
			g.pass = true
			if scenario == "newCommit" {
				g.head = strings.Repeat("4", 40)
			}
			check(t, h.syncPull(t.Context(), task.ID))
			if scenario == "newCommit" {
				want(Failed)
				h.test(t, func(q *transaction) {
					e := must[evidence](q, "evidence", task.ID)
					if e.TestSHA != "" || e.ReviewSHA != "" || g.merges > 0 {
						t.Fatal("stale evidence retained")
					}
				})
				return
			}
			if scenario == "policyOff" {
				want(Review)
				if g.merges != 0 {
					t.Fatal("merge despite opt-out")
				}
				return
			}
			if g.merges != 1 {
				t.Fatal("missing merge", h.view(t).Logs)
			}
			check(t, h.syncPull(t.Context(), task.ID))
			want(Queued)
			regression := worker.Snapshot{SHA: g.merge, Test: proof(g.merge)}
			if scenario == "regressionFailed" {
				regression.Test.Passed = false
			}
			h.job(t, "regression", regression)
			if scenario == "regressionFailed" {
				want(Failed)
				_, err := h.mutate(t.Context(), operation{method: "POST", resource: "tasks", key: task.ID, action: "rollback", user: admin})
				check(t, err)
				revert := strings.Repeat("5", 40)
				h.job(t, "rollback", worker.Snapshot{SHA: revert, Test: proof(revert), Worktree: gitops.Worktree{Branch: "catdori/revert"}})
			} else {
				want(Review)
				check(t, h.syncPull(t.Context(), task.ID))
				h.job(t, "cleanup", worker.Snapshot{SHA: g.head})
			}
			if scenario == "regressionFailed" {
				want(Failed)
				if got := h.view(t).Tasks[0]; !strings.Contains(got.Result, "prepared locally") {
					t.Fatal(got)
				}
			} else {
				want(Completed)
			}
			if g.merges != 1 {
				t.Fatal("duplicate merge")
			}
		})
	}
}
