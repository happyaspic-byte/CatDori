package hub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func (h *Hub) change(t testing.TB, method, resource, key, action string, body any) error {
	t.Helper()
	o := operation{user: admin, method: method, resource: resource, key: key, action: action}
	if body != nil {
		data, err := json.Marshal(body)
		check(t, err)
		o.body = data
	}
	_, err := h.mutate(t.Context(), o)
	return err
}

func TestScopeGuards(t *testing.T) {
	h := newTestHub(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "checkout")
	check(t, os.Mkdir(dir, 0700))
	p := h.submit(t, "projects", Project{Name: "first", Path: dir}).(Project)
	fail := func(dir string) {
		t.Helper()
		if err := h.change(t, "POST", "projects", "", "", Project{Name: "overlap", Path: dir}); err == nil {
			t.Fatalf("registered %s", dir)
		}
	}
	for _, name := range []string{parent, filepath.Join(dir, "nested"), h.home, filepath.Dir(h.home), filepath.Join(h.home, "app"), "../outside", "app/../other", "app\\repo"} {
		fail(name)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(parent, "linked")
		check(t, os.Symlink(dir, link))
		fail(filepath.Join(link, "future"))
	}
	w := h.submit(t, "workers", map[string]string{"host": "builder", "name": "build", "root": "/work"}).(Worker)
	if projectDir(p, node{Worker: w}) != "" {
		t.Fatal("guessed SSH mapping from basename")
	}
	check(t, h.change(t, "PATCH", "projects", p.ID, "", map[string]any{"paths": map[string]string{w.ID: "team/repo"}}))
	fail("team")
	fail("team/repo/sub")
	check(t, h.change(t, "POST", "projects", "", "", Project{Name: "other", Path: "team/other"}))
	if len(h.view(t).Projects) != 2 {
		t.Fatal("project guard or rollback failed")
	}
}

func TestPolicyChangeDisallowsStaleWork(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Change", Kind: "edit"}).(Task)
	check(t, h.change(t, "POST", "tasks", task.ID, "cancel", nil))
	scheduled := h.submit(t, "schedules", Schedule{ProjectID: p.ID, Name: "Hourly", Prompt: "Inspect", Enabled: true, Cron: "0 * * * *"}).(Schedule)
	update := map[string]any{"worktree": true, "test": []string{"make", "check"}}
	if err := h.change(t, "PATCH", "projects", p.ID, "", update); err == nil {
		t.Fatal("retargeted active schedule")
	}
	check(t, h.change(t, "PATCH", "schedules", scheduled.ID, "", map[string]any{"enabled": false}))
	check(t, h.change(t, "PATCH", "projects", p.ID, "", update))
	if err := h.change(t, "POST", "tasks", task.ID, "retry", nil); err == nil {
		t.Fatal("stale task accepted")
	}
	sha := strings.Repeat("e", 40)
	if testPassed(proof(sha), sha, []string{"make", "different"}) {
		t.Fatal("stale test command")
	}
}

func TestSuccessfulReceiptWinsInterruption(t *testing.T) {
	for _, action := range []string{"pause", "cancel"} {
		t.Run(action, func(t *testing.T) {
			h := newTestHub(t)
			p := h.project(t)
			h.online(t)
			task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Change", Kind: "edit"}).(Task)
			r := h.take(t)[0]
			follow, status := "resume", Paused
			if action == "cancel" {
				follow, status = "retry", Canceled
			}
			check(t, h.change(t, "POST", "tasks", task.ID, action, nil))
			if err := h.change(t, "POST", "tasks", task.ID, follow, nil); err == nil {
				t.Fatal("resumed before receipt")
			}
			h.finish(t, r)
			h.finish(t, r)
			if got := h.view(t); got.Tasks[0].Status != status || got.Agents[0].Status != Completed {
				t.Fatalf("lost completion evidence: %+v", got.Tasks)
			}
			check(t, h.change(t, "POST", "tasks", task.ID, follow, nil))
			if runs := h.take(t); len(runs) > 0 {
				t.Fatal("successful attempt replayed")
			}
			got := h.view(t)
			if got.Tasks[0].Status != Completed || got.Tasks[0].Attempts != 1 || len(got.Usage) != 1 {
				t.Fatal("incorrect state after race", got.Tasks)
			}
		})
	}
}

func TestDialogSurvivesParallelRetry(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Study this repository", Kind: "analysis", AgentCount: 3, MaxRetries: 1}).(Task)
	runs := h.take(t)
	if len(runs) != 2 {
		t.Fatalf("need two agents, got %d", len(runs))
	}
	a, b := runs[0], runs[1]
	question := strings.Repeat("a", 65520) + " LAST"
	h.test(t, func(q *transaction) {
		check(t, q.receipt(a, worker.Snapshot{ID: a.ID, Identity: a.Target.Identity, State: worker.Running, Cursor: 1, Events: []worker.Event{{Seq: 1, Event: omp.Event{Kind: "approval", Text: question, ID: "q"}}}}, true))
		check(t, q.receipt(b, worker.Snapshot{ID: b.ID, Identity: b.Target.Identity, State: worker.Failed, Error: "HTTP 503"}, true))
	})
	s := h.view(t)
	if s.Tasks[0].Status != Waiting || len(s.Approvals) != 1 || s.Approvals[0].Question != question {
		t.Fatal("lost dialog or clipped content")
	}
	check(t, h.change(t, "POST", "approvals", s.Approvals[0].ID, "approve", nil))
	if v := h.view(t).Tasks[0]; v.ID != task.ID || v.Status != Running {
		t.Fatal("dialog did not clear")
	}
	h.clock = func() time.Time { return time.Now().Add(15 * time.Second) }
	if len(h.take(t)) != 2 {
		t.Fatal("retry not admitted")
	}
}

func TestPermanentlyInvalidControlDoesNotBlockQueue(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Question", Kind: "question"})
	r := h.take(t)[0]
	if err := h.change(t, "POST", "sessions", r.Job.Session, "message", map[string]string{"text": strings.Repeat("<", 64000)}); err == nil {
		t.Fatal("oversized encoded input accepted")
	}
	h.test(t, func(q *transaction) {
		if len(children[command](q, "command", r.ID)) != 0 {
			t.Fatal("invalid input persisted")
		}
		r.Sent = true
		q.put("active", r.ID, r.TaskID, r)
		q.control(r.ID, omp.Control{Kind: "steer", Text: "old"})
		q.control(r.ID, omp.Control{Kind: "state"})
	})
	got := []string{}
	h.transport.control = func(ctx context.Context, target worker.Target, key string, c omp.Control) error {
		got = append(got, c.Kind)
		if c.Kind == "steer" {
			return worker.ErrRejected
		}
		return nil
	}
	h.transport.poll = func(ctx context.Context, target worker.Target, key string, after int64) (worker.Snapshot, error) {
		return worker.Snapshot{ID: key, Identity: target.Identity, State: worker.Running}, nil
	}
	check(t, h.reconcile(t.Context(), r.ID))
	if strings.Join(got, ",") != "steer,state" {
		t.Fatal(got)
	}
	h.test(t, func(q *transaction) {
		if len(children[command](q, "command", r.ID)) != 0 || len(list[Log](q, "log", "AND json_extract(data,'$.event')='control.rejected'")) != 1 {
			t.Fatal("rejection not recorded")
		}
	})
}

func TestOnlyAdminCanListAccountsAndShutdownNeedsBearer(t *testing.T) {
	h := newTestHub(t)
	token := instance.Token()
	h.config.Users = append(h.config.Users, instance.Account{Name: "guest", Role: "viewer", Digest: instance.Digest(token)})
	s, err := h.query(t.Context(), User{"guest", "viewer"}, "snapshot", "", "")
	check(t, err)
	if len(s.(Snapshot).Users) != 0 || len(h.view(t).Users) != 2 {
		t.Fatal("account visibility")
	}
	var stopped atomic.Bool
	handler := h.Handler(t.Context(), nil, func() { stopped.Store(true) })
	adminToken, err := instance.ReadPrivate(filepath.Join(h.home, "admin.token"))
	check(t, err)
	post := func(path, auth, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", prefix+path, strings.NewReader(body))
		req.Header.Set("X-CatDori", "1")
		req.Header.Set("Authorization", auth)
		if cookie != nil {
			req.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	login := post("login", "", "{\"token\":\""+strings.TrimSpace(string(adminToken))+"\"}", nil)
	if login.Code != 200 {
		t.Fatal(login.Code)
	}
	cookie := login.Result().Cookies()[0]
	for _, auth := range []string{"", "Basic invalid", "Bearer " + token} {
		if w := post("shutdown", auth, "{}", cookie); w.Code < 400 || stopped.Load() {
			t.Fatal("shutdown allowed without admin bearer")
		}
	}
	if w := post("shutdown", "Bearer "+strings.TrimSpace(string(adminToken)), "{}", nil); w.Code != 200 || !stopped.Load() {
		t.Fatal("admin bearer rejected")
	}
}

func TestUnchangedTestDoesNotClaimReview(t *testing.T) {
	for _, kind := range []string{"edit", "test"} {
		t.Run(kind, func(t *testing.T) {
			h := newTestHub(t)
			h.online(t)
			p := h.submit(t, "projects", Project{Name: "checked", Path: t.TempDir(), Worktree: true, Test: []string{"make", "check"}}).(Project)
			task := h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: kind, Prompt: "verify"}).(Task)
			sha := strings.Repeat("b", 40)
			h.job(t, "run", worker.Snapshot{SHA: sha, Worktree: gitops.Worktree{SHA: sha, Base: sha, Branch: "catdori/" + task.ID}, Test: proof(sha)})
			if kind == "edit" {
				if h.view(t).Tasks[0].Status != Failed {
					t.Fatal("empty edit accepted")
				}
				return
			}
			r := h.take(t)[0]
			if r.Job.Mode != "cleanup" || r.Job.SHA != sha || r.Job.Repo != "" {
				t.Fatal(r.Job.Mode)
			}
			h.job(t, "cleanup", worker.Snapshot{SHA: sha})
			if got := h.view(t); got.Tasks[0].Status != Completed || got.Tasks[0].Commit != "" || len(got.Sessions) != 1 {
				t.Fatal(got.Tasks)
			}
			v, err := h.query(t.Context(), admin, "tasks", task.ID, "evidence")
			if err != nil || v.(evidence).TestSHA != sha || v.(evidence).ReviewSHA != "" {
				t.Fatal(v, err)
			}
		})
	}
}

func TestCanceledPublishIntent(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	task := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "test"}).(Task)
	h.test(t, func(q *transaction) {
		q.transition(&task, Review, "")
		q.put("evidence", task.ID, p.ID, evidence{Publishing: true})
	})
	if err := h.change(t, "POST", "tasks", task.ID, "cancel", nil); err == nil {
		t.Fatal("lost intent")
	}
	check(t, h.deferPull(t.Context(), task.ID, errors.Join(errors.New("changed"), gitops.ErrRevisionChanged)))
	if h.view(t).Tasks[0].Status != Failed {
		t.Fatal("stale publication accepted")
	}
}
