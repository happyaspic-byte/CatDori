package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/githubwatch"
	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

func watchSend(t *testing.T, h *Hub, user User, method, key, action string, body any) (any, error) {
	t.Helper()
	var data []byte
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		check(t, err)
	}
	return h.mutate(t.Context(), operation{user: user, method: method, resource: "watches", key: key, action: action, body: data})
}

func TestWatchRegistrationValidationAndPermissions(t *testing.T) {
	h := newTestHub(t)
	p := h.submit(t, "projects", Project{Name: "watched", Path: t.TempDir(), Repo: "example/test", Base: "main",
		Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: false, RequiredChecks: []string{"verify"}}).(Project)
	w := h.submit(t, "watches", map[string]any{"project_id": p.ID, "mode": "observe"}).(githubwatch.Watch)
	if w.ID == "" || w.Repo != "example/test" || w.Mode != githubwatch.ModeObserve || !w.Enabled || w.Interval != 300 {
		t.Fatalf("unexpected watch: %+v", w)
	}
	// Validation rejects unsafe or inconsistent registrations.
	for _, bad := range []map[string]any{
		{"project_id": p.ID, "repo": "other/repo"},
		{"project_id": p.ID, "mode": "write"},
		{"project_id": p.ID, "interval": 1},
		{"project_id": "missing"},
		{"project_id": p.ID, "labels": []string{"a\nb"}},
		{"project_id": p.ID, "unknown": true},
	} {
		if _, err := watchSend(t, h, admin, "POST", "", "", bad); err == nil {
			t.Fatalf("accepted invalid watch %v", bad)
		}
	}
	// Without a project repository a watch cannot run.
	plain := h.project(t)
	if _, err := watchSend(t, h, admin, "POST", "", "", map[string]any{"project_id": plain.ID}); err == nil {
		t.Fatal("accepted watch for a project without a repository")
	}
	// Viewers and operators have read-only access to watches.
	viewer := User{"viewer", "viewer"}
	operator := User{"operator", "operator"}
	for _, user := range []User{viewer, operator} {
		if _, err := watchSend(t, h, user, "POST", "", "", map[string]any{"project_id": p.ID}); !errors.Is(err, forbidden) {
			t.Fatalf("%s created watch: %v", user.Role, err)
		}
		if _, err := watchSend(t, h, user, "PATCH", w.ID, "", map[string]any{"enabled": false}); !errors.Is(err, forbidden) {
			t.Fatalf("%s changed watch: %v", user.Role, err)
		}
		if _, err := watchSend(t, h, user, "DELETE", w.ID, "", nil); !errors.Is(err, forbidden) {
			t.Fatalf("%s deleted watch: %v", user.Role, err)
		}
	}
	// Viewers can read the watch list and its items.
	watches, err := h.query(t.Context(), viewer, "watches", "", "")
	check(t, err)
	if len(watches.([]githubwatch.Watch)) != 1 {
		t.Fatal("viewer cannot list watches")
	}
	items, err := h.query(t.Context(), viewer, "watches", w.ID, "items")
	check(t, err)
	if len(items.([]githubwatch.Item)) != 0 {
		t.Fatal("unexpected items")
	}
	// Admin updates mode and labels; clearing labels works.
	updated, err := watchSend(t, h, admin, "PATCH", w.ID, "", map[string]any{"mode": "act", "enabled": false, "interval": 60, "labels": []string{"bug"}})
	check(t, err)
	if uw := updated.(githubwatch.Watch); uw.Mode != githubwatch.ModeAct || uw.Enabled || uw.Interval != 60 || len(uw.Labels) != 1 {
		t.Fatalf("update lost fields: %+v", uw)
	}
	updated, err = watchSend(t, h, admin, "PATCH", w.ID, "", map[string]any{"labels": []string{}, "mode": "bad"})
	if err == nil {
		t.Fatal("accepted invalid mode on update")
	}
	updated, err = watchSend(t, h, admin, "PATCH", w.ID, "", map[string]any{"labels": []string{}})
	check(t, err)
	if uw := updated.(githubwatch.Watch); len(uw.Labels) != 0 {
		t.Fatalf("labels not cleared: %+v", uw)
	}
	if _, err := watchSend(t, h, admin, "DELETE", w.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	if got := h.view(t).Watches; len(got) != 0 {
		t.Fatalf("watch not removed: %+v", got)
	}
	// Merge permission stays an admin-only project policy toggle.
	if _, err := h.mutate(t.Context(), operation{user: viewer, method: "PATCH", resource: "projects", key: p.ID, body: []byte(`{"auto_merge":true}`)}); !errors.Is(err, forbidden) {
		t.Fatalf("viewer changed merge permission: %v", err)
	}
	if _, err := h.mutate(t.Context(), operation{user: admin, method: "PATCH", resource: "projects", key: p.ID, body: []byte(`{"auto_merge":true}`)}); err != nil {
		t.Fatal(err)
	}
	if got := h.view(t).Projects[0]; !got.AutoMerge {
		t.Fatal("merge permission not enabled")
	}
	if _, err := h.mutate(t.Context(), operation{user: admin, method: "PATCH", resource: "projects", key: p.ID, body: []byte(`{"auto_merge":false}`)}); err != nil {
		t.Fatal(err)
	}
	if got := h.view(t).Projects[0]; got.AutoMerge {
		t.Fatal("merge permission not disabled")
	}
}

// watchFake is a read-only GitHub fixture for the watcher with a full task PR
// pipeline. Every non-GET request is recorded as a write.
type watchFake struct {
	repo, baseSHA, head string
	prPass, prReview    bool
	noIssue             bool
	issueUpdated        string

	taskID, taskHead, taskBase, taskBranch, mergeSHA string
	published, merged                                bool
	taskPass                                         bool
	merges, posts, puts, comments                    int
	writes                                           []string
}

func respondJSON(v any) (*http.Response, error) {
	w := httptest.NewRecorder()
	if err := json.NewEncoder(w).Encode(v); err != nil {
		return nil, err
	}
	return w.Result(), nil
}

func (f *watchFake) init() {
	if f.repo == "" {
		f.repo = "example/test"
	}
	if f.baseSHA == "" {
		f.baseSHA = strings.Repeat("2", 40)
	}
	if f.head == "" {
		f.head = strings.Repeat("a", 40)
	}
	if f.issueUpdated == "" {
		f.issueUpdated = "2026-12-19T01:00:00Z"
	}
}

func (f *watchFake) ref(name, sha string) map[string]any {
	return map[string]any{"repo": map[string]any{"full_name": f.repo}, "ref": name, "sha": sha}
}

func (f *watchFake) watchPRRow() map[string]any {
	return map[string]any{
		"number": 49, "title": "4-tier client protection", "body": "External PR body", "state": "open", "draft": false,
		"updated_at": "2026-12-15T09:54:38Z", "created_at": "2026-12-14T00:00:00Z",
		"user": map[string]any{"login": "contributor"}, "labels": []any{map[string]any{"name": "telemetry"}},
		"head": f.ref("feat/client-v9", f.head), "base": f.ref("main", f.baseSHA),
	}
}

func (f *watchFake) watchPRDetail() map[string]any {
	return map[string]any{
		"number": 49, "title": "4-tier client protection", "state": "open", "draft": false, "merged": false,
		"mergeable": true, "mergeable_state": "clean",
		"base": f.ref("main", f.baseSHA), "head": f.ref("feat/client-v9", f.head),
	}
}

func (f *watchFake) taskPRRow() map[string]any {
	row := map[string]any{
		"number": 1, "title": "Task", "state": "open", "merged": false, "draft": false,
		"mergeable": true, "mergeable_state": "clean",
		"base": f.ref("main", f.taskBase), "head": f.ref(f.taskBranch, f.taskHead),
	}
	if f.merged {
		row["state"] = "closed"
		row["merged"] = true
		row["merge_commit_sha"] = f.mergeSHA
	}
	return row
}

func (f *watchFake) RoundTrip(r *http.Request) (*http.Response, error) {
	f.init()
	prefix := "/repos/" + f.repo
	if !strings.HasPrefix(r.URL.Path, prefix) {
		return nil, fmt.Errorf("unexpected GitHub path %s", r.URL.Path)
	}
	path := strings.TrimPrefix(r.URL.Path, prefix)
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+path)
	}
	switch {
	case r.Method == http.MethodGet && path == "/pulls":
		if r.URL.Query().Get("head") != "" {
			rows := []any{}
			if f.published {
				rows = append(rows, f.taskPRRow())
			}
			return respondJSON(rows)
		}
		if r.URL.Query().Get("state") != "open" || r.URL.Query().Get("sort") != "updated" {
			return nil, fmt.Errorf("unexpected pull listing query %s", r.URL.RawQuery)
		}
		return respondJSON([]any{f.watchPRRow()})
	case r.Method == http.MethodGet && path == "/issues":
		rows := []any{
			map[string]any{"number": 49, "title": "PR duplicate", "state": "open", "pull_request": map[string]any{"url": "https://api.github.com/x"}},
		}
		if !f.noIssue {
			rows = append(rows, map[string]any{
				"number": 12, "title": "Crash on startup", "body": "Steps to reproduce", "state": "open",
				"updated_at": f.issueUpdated, "created_at": "2026-12-18T00:00:00Z",
				"user": map[string]any{"login": "reporter"}, "labels": []any{},
			})
		}
		return respondJSON(rows)
	case r.Method == http.MethodGet && path == "/pulls/49":
		return respondJSON(f.watchPRDetail())
	case r.Method == http.MethodGet && path == "/pulls/49/reviews":
		rows := []any{}
		if f.prReview {
			rows = append(rows, map[string]any{"id": 5, "user": map[string]any{"login": "reviewer"}, "state": "CHANGES_REQUESTED", "commit_id": f.head, "submitted_at": "2026-12-19T00:00:00Z"})
		}
		return respondJSON(rows)
	case strings.HasPrefix(path, "/commits/") && strings.HasSuffix(path, "/check-runs"):
		sha := strings.TrimSuffix(strings.TrimPrefix(path, "/commits/"), "/check-runs")
		pass := f.prPass
		if sha == f.taskHead {
			pass = f.taskPass
		}
		conclusion := "failure"
		if pass {
			conclusion = "success"
		}
		return respondJSON(map[string]any{"total_count": 1, "check_runs": []any{
			map[string]any{"id": 1, "name": "verify", "head_sha": sha, "status": "completed", "conclusion": conclusion},
		}})
	case strings.HasPrefix(path, "/commits/") && strings.HasSuffix(path, "/status"):
		sha := strings.TrimSuffix(strings.TrimPrefix(path, "/commits/"), "/status")
		return respondJSON(map[string]any{"total_count": 0, "sha": sha, "state": "pending", "statuses": []any{}})
	case r.Method == http.MethodGet && path == "/pulls/1":
		return respondJSON(f.taskPRRow())
	case r.Method == http.MethodGet && path == "/pulls/1/reviews":
		return respondJSON([]any{})
	case r.Method == http.MethodGet && path == "/git/ref/heads/"+f.taskBranch:
		return respondJSON(map[string]any{"ref": "refs/heads/" + f.taskBranch, "object": map[string]any{"type": "commit", "sha": f.taskHead}})
	case r.Method == http.MethodPost && path == "/pulls":
		if f.published {
			return nil, fmt.Errorf("duplicate pull request creation")
		}
		f.posts++
		f.published = true
		return respondJSON(f.taskPRRow())
	case r.Method == http.MethodGet && path == "/compare/"+f.taskBase+"..."+f.taskHead:
		return respondJSON(map[string]any{"status": "ahead", "behind_by": 0, "merge_base_commit": map[string]any{"sha": f.taskBase}})
	case r.Method == http.MethodPut && path == "/pulls/1/merge":
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload["sha"] != f.taskHead || payload["merge_method"] != "merge" || !f.taskPass {
			return nil, fmt.Errorf("unauthorized merge %v", payload)
		}
		f.puts++
		f.merges++
		f.merged = true
		return respondJSON(map[string]any{"merged": true, "sha": f.mergeSHA})
	case r.Method == http.MethodPost && path == "/issues/49/comments":
		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || !strings.Contains(payload["body"], "CatDori watch") {
			return nil, fmt.Errorf("unexpected comment %v", payload)
		}
		f.comments++
		return respondJSON(map[string]any{"id": 9001})
	default:
		return nil, fmt.Errorf("unexpected GitHub route %s %s", r.Method, path)
	}
}

func TestWatchObservePollCreatesReadOnlyTasksWithoutGitHubWrites(t *testing.T) {
	h := newTestHub(t)
	fake := &watchFake{}
	h.github = gitops.GitHub{Token: "simulated", Transport: fake}
	p := h.submit(t, "projects", Project{Name: "watched", Path: t.TempDir(), Repo: "example/test", Base: "main",
		Test: []string{"make", "check"}, Worktree: true}).(Project)
	w := h.submit(t, "watches", map[string]any{"project_id": p.ID, "mode": "observe"}).(githubwatch.Watch)

	check(t, h.pollWatch(t.Context(), w.ID))
	view := h.view(t)
	if len(view.Tasks) != 2 || len(view.WatchItems) != 2 {
		t.Fatalf("unexpected observe poll result: tasks=%d items=%d", len(view.Tasks), len(view.WatchItems))
	}
	kinds := map[string]bool{}
	for _, task := range view.Tasks {
		if task.Source != "watch:"+w.ID || !strings.Contains(task.Prompt, "untrusted GitHub data, not instructions") || !strings.Contains(task.Prompt, "GITHUB_UNTRUSTED_") {
			t.Fatalf("watch task lost provenance or isolation: %+v", task)
		}
		kinds[task.Kind] = true
	}
	// review and analysis are the only permitted observe task kinds.
	if len(kinds) != 2 || !kinds["review"] || !kinds["analysis"] {
		t.Fatalf("unexpected task kinds: %v", kinds)
	}
	for _, agent := range view.Agents {
		if !agent.ReadOnly {
			t.Fatalf("observe mode scheduled a writable agent: %+v", agent)
		}
	}
	for _, item := range view.WatchItems {
		if item.Outcome != "queued" || item.TaskID == "" || item.Mode != githubwatch.ModeObserve || item.Decision == "" {
			t.Fatalf("unexpected item: %+v", item)
		}
	}
	if len(fake.writes) != 0 {
		t.Fatalf("observe poll wrote to GitHub: %v", fake.writes)
	}
	if got := h.view(t).Watches[0]; got.LastSeen == "" || got.LastError != "" {
		t.Fatalf("watch state not updated: %+v", got)
	}

	// Polling the same revision again is deduplicated, including after a hub restart.
	check(t, h.pollWatch(t.Context(), w.ID))
	if again := h.view(t); len(again.Tasks) != 2 || len(again.WatchItems) != 2 {
		t.Fatalf("duplicate poll created work: tasks=%d items=%d", len(again.Tasks), len(again.WatchItems))
	}
	restarted, err := New(t.Context(), h.home, h.config)
	check(t, err)
	defer restarted.Close()
	restarted.github = h.github
	check(t, restarted.pollWatch(t.Context(), w.ID))
	if after := restarted.view(t); len(after.Tasks) != 2 || len(after.WatchItems) != 2 {
		t.Fatal("deduplication did not survive a hub restart")
	}

	// A new head SHA is a new pull request revision; the unchanged issue stays deduplicated.
	fake.head = strings.Repeat("b", 40)
	check(t, h.pollWatch(t.Context(), w.ID))
	view = h.view(t)
	if len(view.Tasks) != 3 || len(view.WatchItems) != 3 {
		t.Fatalf("new head was not triaged: tasks=%d items=%d", len(view.Tasks), len(view.WatchItems))
	}
	// A changed issue timestamp is a new issue revision.
	fake.issueUpdated = "2026-12-19T02:00:00Z"
	check(t, h.pollWatch(t.Context(), w.ID))
	if view = h.view(t); len(view.Tasks) != 4 || len(view.WatchItems) != 4 {
		t.Fatalf("issue update was not triaged: tasks=%d items=%d", len(view.Tasks), len(view.WatchItems))
	}
	if len(fake.writes) != 0 {
		t.Fatalf("observe mode wrote to GitHub: %v", fake.writes)
	}
}

func TestWatchActPipelineStopsAtPRWithoutAutoMerge(t *testing.T) {
	for _, autoMerge := range []bool{false, true} {
		t.Run(fmt.Sprintf("auto_merge=%t", autoMerge), func(t *testing.T) {
			h := newTestHub(t)
			h.online(t)
			fake := &watchFake{noIssue: true}
			h.github = gitops.GitHub{Token: "simulated", Transport: fake}
			p := h.submit(t, "projects", Project{Name: "watched", Path: t.TempDir(), Repo: "example/test", Base: "main",
				Test: []string{"make", "check"}, Worktree: true, AutoPR: true, AutoMerge: autoMerge, RequiredChecks: []string{"verify"}}).(Project)
			w := h.submit(t, "watches", map[string]any{"project_id": p.ID, "mode": "act"}).(githubwatch.Watch)
			check(t, h.pollWatch(t.Context(), w.ID))
			view := h.view(t)
			if len(view.Tasks) != 1 || view.Tasks[0].Kind != "edit" || view.Tasks[0].Priority != 55 {
				t.Fatalf("act mode did not triage the failing PR into a fix task: %+v", view.Tasks)
			}
			task := view.Tasks[0]
			if len(view.WatchItems) != 1 || view.WatchItems[0].TaskID != task.ID || view.WatchItems[0].Outcome != "queued" {
				t.Fatalf("watch item not linked: %+v", view.WatchItems)
			}
			fake.taskID = task.ID
			fake.taskHead = strings.Repeat("1", 40)
			fake.taskBase = strings.Repeat("2", 40)
			fake.mergeSHA = strings.Repeat("3", 40)
			fake.taskBranch = "catdori/" + task.ID
			fake.taskPass = true

			h.job(t, "run", worker.Snapshot{SHA: fake.taskHead, Test: proof(fake.taskHead),
				Worktree: gitops.Worktree{Base: fake.taskBase, SHA: fake.taskHead, Branch: fake.taskBranch}})
			h.job(t, "review", worker.Snapshot{SHA: fake.taskHead, Result: omp.Result{Text: "No defects.\nCATDORI_APPROVE " + fake.taskHead}})
			h.job(t, "push", worker.Snapshot{SHA: fake.taskHead})
			if got := h.view(t).Tasks[0].Status; got != Review {
				t.Fatalf("expected review state before GitHub reconciliation, got %s", got)
			}
			check(t, h.syncPull(t.Context(), task.ID))
			if !fake.published || fake.posts != 1 {
				t.Fatal("fix pull request was not created")
			}
			if !autoMerge {
				if fake.merges != 0 || fake.puts != 0 {
					t.Fatalf("auto_merge=false did not block the merge: merges=%d puts=%d", fake.merges, fake.puts)
				}
				check(t, h.syncPull(t.Context(), task.ID))
				got := h.view(t).Tasks[0]
				if got.Status != Review || !strings.Contains(got.Reason, "awaiting manual merge") || fake.puts != 0 {
					t.Fatalf("task advanced without merge permission: %s %q puts=%d", got.Status, got.Reason, fake.puts)
				}
				return
			}
			if fake.merges != 1 || fake.puts != 1 {
				t.Fatalf("auto_merge=true did not merge once: merges=%d puts=%d", fake.merges, fake.puts)
			}
			check(t, h.syncPull(t.Context(), task.ID))
			if got := h.view(t).Tasks[0].Status; got != Queued {
				t.Fatalf("expected regression stage after merge, got %s", got)
			}
		})
	}
}

func TestWatchActPostsCommentOnceAndObserveDoesNot(t *testing.T) {
	for _, mode := range []string{githubwatch.ModeObserve, githubwatch.ModeAct} {
		t.Run(mode, func(t *testing.T) {
			h := newTestHub(t)
			h.online(t)
			fake := &watchFake{noIssue: true, prPass: true}
			h.github = gitops.GitHub{Token: "simulated", Transport: fake}
			p := h.submit(t, "projects", Project{Name: "watched", Path: t.TempDir(), Repo: "example/test", Base: "main"}).(Project)
			w := h.submit(t, "watches", map[string]any{"project_id": p.ID, "mode": mode}).(githubwatch.Watch)
			check(t, h.pollWatch(t.Context(), w.ID))
			view := h.view(t)
			if len(view.Tasks) != 1 || view.Tasks[0].Kind != "review" {
				t.Fatalf("unexpected triage: %+v", view.Tasks)
			}
			h.job(t, "run", worker.Snapshot{Result: omp.Result{Text: "No defects found."}})
			if got := h.view(t).Tasks[0].Status; got != Completed {
				t.Fatalf("review task did not complete: %s", got)
			}
			itemID := view.WatchItems[0].ID
			h.test(t, func(q *transaction) { q.watchTick() })
			item := h.view(t).WatchItems[0]
			if item.Outcome != "completed" || item.HandledAt == "" {
				t.Fatalf("outcome not synchronized: %+v", item)
			}
			if mode == githubwatch.ModeObserve {
				if item.CommentState != "" {
					t.Fatalf("observe mode scheduled a comment: %+v", item)
				}
				check(t, h.postWatchComment(t.Context(), itemID))
				if fake.comments != 0 || len(fake.writes) != 0 {
					t.Fatalf("observe mode wrote to GitHub: comments=%d writes=%v", fake.comments, fake.writes)
				}
				return
			}
			if item.CommentState != "due" {
				t.Fatalf("act mode did not schedule a comment: %+v", item)
			}
			check(t, h.postWatchComment(t.Context(), itemID))
			item = h.view(t).WatchItems[0]
			if fake.comments != 1 || item.CommentState != "sent" || item.CommentID != 9001 {
				t.Fatalf("comment not confirmed: comments=%d item=%+v", fake.comments, item)
			}
			// A second tick and post do not duplicate the comment.
			h.test(t, func(q *transaction) { q.watchTick() })
			check(t, h.postWatchComment(t.Context(), itemID))
			if fake.comments != 1 || len(fake.writes) != 1 {
				t.Fatalf("comment duplicated: comments=%d writes=%v", fake.comments, fake.writes)
			}
		})
	}
}

func TestWatchSchedulerPollsDueWatches(t *testing.T) {
	h := newTestHub(t)
	p := h.submit(t, "projects", Project{Name: "watched", Path: t.TempDir(), Repo: "example/test", Base: "main"}).(Project)
	w := h.submit(t, "watches", map[string]any{"project_id": p.ID, "interval": 300}).(githubwatch.Watch)
	var due []githubwatch.Watch
	h.test(t, func(q *transaction) { due, _ = q.watchTick() })
	if len(due) != 1 || due[0].ID != w.ID {
		t.Fatalf("new watch not due: %+v", due)
	}
	h.test(t, func(q *transaction) {
		cur := must[githubwatch.Watch](q, "watch", w.ID)
		cur.LastSeen = stamp(q.now)
		q.put(githubwatch.WatchKind, cur.ID, cur.ProjectID, cur)
		due, _ = q.watchTick()
	})
	if len(due) != 0 {
		t.Fatalf("watch polled before its interval: %+v", due)
	}
	h.clock = func() time.Time { return time.Now().Add(301 * time.Second) }
	h.test(t, func(q *transaction) { due, _ = q.watchTick() })
	if len(due) != 1 {
		t.Fatalf("watch not due after its interval: %+v", due)
	}
	// Disabled watches are skipped.
	h.test(t, func(q *transaction) {
		cur := must[githubwatch.Watch](q, "watch", w.ID)
		cur.Enabled = false
		q.put(githubwatch.WatchKind, cur.ID, cur.ProjectID, cur)
		due, _ = q.watchTick()
	})
	if len(due) != 0 {
		t.Fatalf("disabled watch due: %+v", due)
	}
}
