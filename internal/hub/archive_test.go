package hub

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/omp"
)

func conflictError(err error) bool {
	var p *problem
	return errors.As(err, &p) && p.code == http.StatusConflict
}

func TestTaskArchiveLifecycleAndPermissions(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	operator := User{"operator", "operator"}
	viewer := User{"viewer", "viewer"}
	act := func(user User, taskID, action string) (Task, error) {
		t.Helper()
		value, err := h.mutate(t.Context(), operation{user: user, method: "POST", resource: "tasks", key: taskID, action: action})
		if err != nil {
			return Task{}, err
		}
		return value.(Task), nil
	}
	read := func(taskID string) Task {
		t.Helper()
		value, err := h.query(t.Context(), admin, "tasks", taskID, "")
		check(t, err)
		return value.(Task)
	}
	list := func(archived string) []Task {
		t.Helper()
		value, err := h.queryArchived(t.Context(), admin, "tasks", "", "", archived)
		check(t, err)
		rows, ok := value.([]Task)
		if !ok {
			t.Fatalf("expected a task list, got %T", value)
		}
		return rows
	}
	ids := func(tasks []Task) []string {
		out := []string{}
		for _, task := range tasks {
			out = append(out, task.ID)
		}
		slices.Sort(out)
		return out
	}
	counts := func() map[string]int {
		t.Helper()
		value, err := h.query(t.Context(), admin, "status", "", "")
		check(t, err)
		return value.(map[string]any)["tasks"].(map[string]int)
	}

	// Queued and running work cannot be archived.
	queued := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Still queued", Kind: "question"}).(Task)
	if _, err := act(operator, queued.ID, "archive"); !conflictError(err) || !strings.Contains(err.Error(), "only completed, failed or canceled") {
		t.Fatalf("queued archive: %v", err)
	}
	run := h.take(t)
	// The queued task was dispatched first; finish it so a second task can run.
	if len(run) != 1 || run[0].TaskID != queued.ID {
		t.Fatalf("unexpected dispatch %+v", run)
	}
	if reading := read(queued.ID); reading.Status != Running {
		t.Fatalf("expected running task, got %s", reading.Status)
	}
	if _, err := act(operator, queued.ID, "archive"); !conflictError(err) {
		t.Fatalf("running archive: %v", err)
	}

	// Complete the task with a metered usage event.
	spent := omp.Event{Kind: "usage", Model: "custom/test", Usage: &omp.Usage{Input: 5, Output: 6, Total: 11, CostUSD: 0.5, CostKnown: true}}
	h.finish(t, run[0], spent)
	done := read(queued.ID)
	if done.Status != Completed || done.Cost != 0.5 || done.ArchivedAt != "" {
		t.Fatalf("completion fixture: %+v", done)
	}

	// Only operator and admin may archive; a viewer is rejected.
	if _, err := act(viewer, done.ID, "archive"); !errors.Is(err, forbidden) {
		t.Fatalf("viewer archive: %v", err)
	}
	if _, err := act(operator, done.ID, "unarchive"); !conflictError(err) {
		t.Fatalf("unarchive active task: %v", err)
	}
	archived, err := act(operator, done.ID, "archive")
	check(t, err)
	if archived.ArchivedAt == "" || archived.Status != Completed || archived.Cost != done.Cost || archived.FinishedAt != done.FinishedAt || archived.UpdatedAt != done.UpdatedAt {
		t.Fatalf("archive changed task history: %+v", archived)
	}
	if _, err := act(operator, done.ID, "archive"); !conflictError(err) {
		t.Fatalf("duplicate archive: %v", err)
	}

	// Archived tasks keep their detail, attempts, evidence and usage rows.
	if stored := read(done.ID); stored.ArchivedAt != archived.ArchivedAt {
		t.Fatalf("archived detail lost: %+v", stored)
	}
	for _, action := range []string{"attempts", "evidence"} {
		if _, err := h.query(t.Context(), viewer, "tasks", done.ID, action); err != nil {
			t.Fatalf("archived %s: %v", action, err)
		}
	}
	view := h.view(t)
	found, usage := false, false
	for _, task := range view.Tasks {
		if task.ID == done.ID && task.ArchivedAt != "" {
			found = true
		}
	}
	for _, u := range view.Usage {
		if u.TaskID == done.ID && u.Total == 11 {
			usage = true
		}
	}
	if !found || !usage {
		t.Fatalf("snapshot dropped archived task or usage: %+v", view.Tasks)
	}

	// Archived tasks answer lifecycle and steering requests with a conflict.
	for _, action := range []string{"retry", "resume", "cancel", "pause"} {
		if _, err := act(operator, done.ID, action); !conflictError(err) || !strings.Contains(err.Error(), "archived") {
			t.Fatalf("archived %s: %v", action, err)
		}
	}
	var sessionID string
	for _, s := range view.Sessions {
		if s.TaskID == done.ID {
			sessionID = s.ID
		}
	}
	if sessionID == "" {
		t.Fatal("missing session for completed task")
	}
	if _, err := h.mutate(t.Context(), operation{user: operator, method: "POST", resource: "sessions", key: sessionID, action: "message", body: []byte(`{"text":"continue"}`)}); !conflictError(err) {
		t.Fatalf("archived follow-up: %v", err)
	}

	// Canceled and failed tasks are terminal too. Failed work also checks
	// rollback and retry guards while archived.
	canceled := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Cancel me", Kind: "question"}).(Task)
	if _, err := act(operator, canceled.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := act(operator, canceled.ID, "archive"); err != nil {
		t.Fatal(err)
	}
	failed := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Fail me", Kind: "question"}).(Task)
	h.test(t, func(q *transaction) {
		task := must[Task](q, "task", failed.ID)
		q.transition(&task, Failed, "fixture failure")
	})
	if _, err := act(operator, failed.ID, "archive"); err != nil {
		t.Fatal(err)
	}
	if _, err := act(operator, failed.ID, "retry"); !conflictError(err) || !strings.Contains(err.Error(), "archived") {
		t.Fatalf("archived retry: %v", err)
	}
	var rollbackErr error
	h.test(t, func(q *transaction) {
		task := must[Task](q, "task", failed.ID)
		rollbackErr = q.rollback(&task)
	})
	if rollbackErr == nil || !strings.Contains(rollbackErr.Error(), "archived") {
		t.Fatalf("archived rollback: %v", rollbackErr)
	}

	// Default task listing hides archived work; archived selects the rest.
	// Status counts report active tasks only.
	if got := ids(list("")); len(got) != 0 {
		t.Fatalf("default list included archived tasks: %v", got)
	}
	finished := []string{done.ID, canceled.ID, failed.ID}
	slices.Sort(finished)
	if got := ids(list("all")); !slices.Equal(got, finished) {
		t.Fatalf("all list %v, want %v", got, finished)
	}
	if got := ids(list("only")); !slices.Equal(got, finished) {
		t.Fatalf("archived list %v, want %v", got, finished)
	}
	if _, err := h.queryArchived(t.Context(), admin, "tasks", "", "", "recent"); err == nil {
		t.Fatal("invalid archived filter accepted")
	}
	if active := counts(); len(active) != 0 {
		t.Fatalf("status counted archived tasks: %v", active)
	}

	// A dependency on an archived completed task still resolves.
	next := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "After archived", Kind: "question", Dependencies: []string{done.ID}}).(Task)
	if next.Status != Queued || next.Dependencies[0] != done.ID {
		t.Fatalf("dependency on archived task: %+v", next)
	}
	if active := counts(); active[Queued] != 1 || active[Completed] != 0 {
		t.Fatalf("status counts with active work: %v", active)
	}

	// Unarchive restores the task to default lists; repeating it conflicts.
	restored, err := act(operator, done.ID, "unarchive")
	check(t, err)
	if restored.ArchivedAt != "" {
		t.Fatalf("unarchive kept archived_at: %+v", restored)
	}
	if _, err := act(operator, done.ID, "unarchive"); !conflictError(err) {
		t.Fatalf("duplicate unarchive: %v", err)
	}
	if got := ids(list("")); !slices.Contains(got, done.ID) || slices.Contains(got, canceled.ID) {
		t.Fatalf("default list after unarchive: %v", got)
	}
}

func TestTaskArchiveHTTPFilterAndRoleChecks(t *testing.T) {
	h := newTestHub(t)
	p := h.project(t)
	h.online(t)
	adminToken, operatorToken, viewerToken := instance.Token(), instance.Token(), instance.Token()
	h.config.Users = append(h.config.Users,
		instance.Account{Name: "root", Role: "admin", Digest: instance.Digest(adminToken)},
		instance.Account{Name: "ops", Role: "operator", Digest: instance.Digest(operatorToken)},
		instance.Account{Name: "guest", Role: "viewer", Digest: instance.Digest(viewerToken)},
	)
	done := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Completed task", Kind: "question"}).(Task)
	run := h.take(t)
	h.finish(t, run[0])
	active := h.submit(t, "tasks", Input{ProjectID: p.ID, Prompt: "Open task", Kind: "question"}).(Task)
	handler := h.Handler(t.Context(), nil, nil)
	do := func(method, path, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, prefix+path, strings.NewReader(`{}`))
		req.Header.Set("Authorization", "Bearer "+token)
		if method != "GET" {
			req.Header.Set("X-CatDori", "1")
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	readList := func(path string) []Task {
		t.Helper()
		w := do("GET", path, viewerToken)
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		var tasks []Task
		check(t, json.Unmarshal(w.Body.Bytes(), &tasks))
		return tasks
	}
	archivedNow := func(path string) []string {
		out := []string{}
		for _, task := range readList(path) {
			if task.ArchivedAt != "" {
				out = append(out, task.ID)
			}
		}
		return out
	}
	if read := readList("tasks"); len(read) == 0 || len(archivedNow("tasks")) != 0 {
		t.Fatal("default list included archived task")
	}
	if w := do("GET", "tasks?archived=bogus", viewerToken); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid filter: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "tasks/"+done.ID+"/archive", viewerToken); w.Code != http.StatusForbidden {
		t.Fatalf("viewer archive: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "tasks/"+active.ID+"/archive", operatorToken); w.Code != http.StatusConflict {
		t.Fatalf("non-terminal archive: %d %s", w.Code, w.Body.String())
	}
	w := do("POST", "tasks/"+done.ID+"/archive", operatorToken)
	if w.Code != http.StatusOK {
		t.Fatalf("operator archive: %d %s", w.Code, w.Body.String())
	}
	var archived Task
	check(t, json.Unmarshal(w.Body.Bytes(), &archived))
	if archived.ArchivedAt == "" {
		t.Fatal("archive response missing archived_at")
	}
	if got := readList("tasks"); len(got) != 1 || got[0].ID != active.ID {
		t.Fatalf("default HTTP list: %+v", got)
	}
	if got := readList("tasks?archived=all"); len(got) != 2 {
		t.Fatalf("all HTTP list: %+v", got)
	}
	if got := archivedNow("tasks?archived=only"); !slices.Equal(got, []string{done.ID}) {
		t.Fatalf("archived HTTP list: %v", got)
	}
	if w := do("POST", "tasks/"+done.ID+"/unarchive", viewerToken); w.Code != http.StatusForbidden {
		t.Fatalf("viewer unarchive: %d %s", w.Code, w.Body.String())
	}
	if w := do("POST", "tasks/"+done.ID+"/unarchive", operatorToken); w.Code != http.StatusOK {
		t.Fatalf("operator unarchive: %d %s", w.Code, w.Body.String())
	}
	if got := readList("tasks?archived=only"); len(got) != 0 {
		t.Fatalf("archived list after unarchive: %+v", got)
	}
}
