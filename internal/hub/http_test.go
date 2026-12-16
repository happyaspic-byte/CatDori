package hub

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

func TestHTTPDashboardAuthRolesAndLiveUpdates(t *testing.T) {
	h := newTestHub(t)
	token := instance.Token()
	h.config.Users = append(h.config.Users, instance.Account{Name: "test", Role: "admin", Digest: instance.Digest(token)})
	viewer := instance.Token()
	h.config.Users = append(h.config.Users, instance.Account{Name: "guest", Role: "viewer", Digest: instance.Digest(viewer)})
	server := httptest.NewServer(h.Handler(t.Context(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "dashboard") }), nil))
	defer server.Close()
	client := server.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	request := func(method, path, auth string, v any, csrf bool, origin string, code int) []byte {
		t.Helper()
		b, _ := json.Marshal(v)
		req, e := http.NewRequestWithContext(t.Context(), method, server.URL+path, bytes.NewReader(b))
		check(t, e)
		if auth != "" {
			req.Header.Set("Authorization", "Bearer "+auth)
		}
		if csrf {
			req.Header.Set("X-CatDori", "1")
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		resp, e := client.Do(req)
		check(t, e)
		defer resp.Body.Close()
		data, e := io.ReadAll(resp.Body)
		check(t, e)
		if resp.StatusCode != code {
			t.Fatalf("%s %s got %d expected %d: %s", method, path, resp.StatusCode, code, data)
		}
		if resp.Header.Get("Content-Security-Policy") == "" {
			t.Fatal("missing content policy")
		}
		return data
	}
	if got := request("GET", "/", "", nil, false, "", 200); string(got) != "dashboard" {
		t.Fatal("missing dashboard")
	}
	request("GET", "/healthz", "", nil, false, "", 200)
	request("GET", prefix+"snapshot", "", nil, false, "", 401)
	request("POST", prefix+"login", "", map[string]string{"token": token}, false, "", 403)
	request("POST", prefix+"login", "", map[string]string{"token": token}, true, "http://outside.invalid", 403)
	request("POST", prefix+"login", "", map[string]string{"token": "bad"}, true, server.URL, 401)
	request("POST", prefix+"login", "", map[string]string{"token": token}, true, server.URL, 200)
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + prefix + "events"
	dialer := websocket.Dialer{Jar: jar, HandshakeTimeout: 3 * time.Second}
	ws, _, e := dialer.DialContext(t.Context(), endpoint, http.Header{"Origin": {server.URL}})
	check(t, e)
	defer ws.Close()
	notified := func() {
		t.Helper()
		check(t, ws.SetReadDeadline(time.Now().Add(5*time.Second)))
		var v map[string]string
		check(t, ws.ReadJSON(&v))
		if v["event"] != "invalidate" {
			t.Fatal("missing invalidation", v)
		}
	}
	notified()
	request("POST", prefix+"projects", viewer, map[string]string{"name": "foo"}, true, server.URL, 403)
	data := request("POST", prefix+"projects", "", map[string]string{"name": "dashboard", "path": t.TempDir()}, true, server.URL, 200)
	var p Project
	check(t, json.Unmarshal(data, &p))
	notified()
	v := map[string]string{"project_id": p.ID, "prompt": "account secret=veryprivate"}
	request("POST", prefix+"tasks", "", v, true, server.URL, 200)
	notified()
	data = request("GET", prefix+"snapshot", "", nil, false, server.URL, 200)
	var s Snapshot
	check(t, json.Unmarshal(data, &s))
	if len(s.Tasks) != 1 || len(s.Sessions) != 1 || s.User.Name != "test" || strings.Contains(string(data), token) || strings.Contains(string(data), "veryprivate") {
		t.Fatal("unexpected snapshot")
	}
	request("POST", prefix+"logout", "", nil, true, server.URL, 200)
	request("GET", prefix+"tasks", "", nil, false, "", 401)
	request("GET", prefix+"tasks", viewer, nil, false, "", 200)
	request("POST", prefix+"tasks", viewer, v, true, server.URL, 403)
}

func TestWorkerProjectAndSettingValidation(t *testing.T) {
	h := newTestHub(t)
	project := h.project(t)
	send := func(method, resource, key string, body any) error {
		t.Helper()
		b, _ := json.Marshal(body)
		_, err := h.mutate(t.Context(), operation{user: admin, method: method, resource: resource, key: key, body: b})
		return err
	}
	for _, p := range []map[string]any{
		{"path": h.home}, {"auto_merge": true}, {"test": []string{"make"}}, {"worktree": true, "auto_pr": true}, {"name": ""},
	} {
		if send("PATCH", "projects", project.ID, p) == nil {
			t.Fatal("accepted invalid project", p)
		}
	}
	if send("POST", "workers", "", map[string]string{"host": "-F", "name": "bad", "root": "/work"}) == nil {
		t.Fatal("accepted host option")
	}
	w := h.submit(t, "workers", map[string]any{"host": "user@worker", "root": "/work", "name": "build", "projects": []string{project.ID}}).(Worker)
	check(t, send("PATCH", "workers", w.ID, map[string]string{"status": "draining"}))
	check(t, send("DELETE", "workers", w.ID, nil))
	if len(h.view(t).Workers) != 1 {
		t.Fatal("worker not removed")
	}
	for _, v := range []map[string]any{{"max_agents": 0}, {"timeout_sec": -1}, {"roles": map[string]any{"xyz": map[string]string{"model": "no"}}}, {"daily_budget": -1}} {
		if send("PATCH", "settings", "", v) == nil {
			t.Fatal("invalid settings accepted")
		}
	}
	check(t, send("PATCH", "settings", "", map[string]any{"max_agents": 8, "superkit": true}))
	if h.view(t).Settings.MaxAgents != 8 {
		t.Fatal("settings mutation lost")
	}
}

func TestSnapshotCacheGenerationsAndAccountIsolation(t *testing.T) {
	h := newTestHub(t)
	administrator := instance.Token()
	viewer := instance.Token()
	h.config.Users = append(h.config.Users, instance.Account{Name: "alice", Role: "admin", Digest: instance.Digest(administrator)}, instance.Account{Name: "bob", Role: "viewer", Digest: instance.Digest(viewer)})
	handler := h.Handler(t.Context(), nil, nil)
	request := func(resource, token string, dst any) {
		t.Helper()
		req := httptest.NewRequest("GET", prefix+resource, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, req)
		if out.Code != 200 {
			t.Fatal(out.Code)
		}
		check(t, json.Unmarshal(out.Body.Bytes(), dst))
	}
	view := func(token string) Snapshot {
		var s Snapshot
		request("snapshot", token, &s)
		return s
	}
	for range 2 {
		first := view(administrator)
		if first.User.Name != "alice" || len(first.Users) != 3 || len(first.Projects) != 0 {
			t.Fatal("wrong admin view")
		}
	}
	second := view(viewer)
	if second.User.Name != "bob" || len(second.Users) > 0 {
		t.Fatal("admin view was reused")
	}
	p := h.project(t)
	h.submit(t, "tasks", Input{ProjectID: p.ID, Kind: "question", Prompt: "show status"})
	if latest := view(viewer); len(latest.Projects) != 1 || len(latest.Tasks) != 1 {
		t.Fatal("stale view")
	}
	var status struct {
		Projects, Sessions int
		Tasks              map[string]int
	}
	request("status", viewer, &status)
	if status.Projects != 1 || status.Sessions != 1 || status.Tasks[Queued] != 1 {
		t.Fatal(status)
	}
}
