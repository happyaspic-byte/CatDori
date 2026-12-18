package hub

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/happyaspic-byte/CatDori/internal/instance"
)

const prefix = "/api/v1/"
const cookieName = "catdori_session"
const loginLifetime = 12 * time.Hour

type browserSession struct {
	User
	expires time.Time
}
type api struct {
	hub      *Hub
	root     context.Context
	shutdown func()
	mu       sync.Mutex
	sessions map[string]browserSession
	buckets  map[string]bucket
	view     snapshotCache
}
type bucket struct {
	start time.Time
	count int
}

// Handler serves same-origin UI and API. Bind only to the configured loopback
// address. Remote ingress must preserve Host and terminate TLS at the proxy.
func (h *Hub) Handler(ctx context.Context, ui http.Handler, shutdown func()) http.Handler {
	a := &api{hub: h, root: ctx, shutdown: shutdown, sessions: map[string]browserSession{}, buckets: map[string]bucket{}}
	mux := http.NewServeMux()
	mux.Handle(prefix, a)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if err := h.db.PingContext(r.Context()); err != nil {
			writeJSON(w, 503, map[string]string{"status": "database unavailable"})
			return
		}
		state := "ok"
		if h.frozen {
			state = "restore_review"
		}
		writeJSON(w, 200, map[string]string{"status": state, "version": instance.Version})
	})
	if ui != nil {
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "GET" && r.Method != "HEAD" {
				reject(w, 405, "unsupported method")
				return
			}
			ui.ServeHTTP(w, r)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
func reject(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
}
func (a *api) allow(key string, maxCount int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if len(a.buckets) > 1024 {
		for k, b := range a.buckets {
			if now.Sub(b.start) >= time.Minute {
				delete(a.buckets, k)
			}
		}
	}
	b := a.buckets[key]
	if now.Sub(b.start) >= time.Minute {
		b = bucket{start: now}
	}
	b.count++
	a.buckets[key] = b
	return b.count <= maxCount
}
func (a *api) authenticate(r *http.Request) (User, bool) {
	if auth := r.Header.Get("Authorization"); auth != "" {
		token, bearer := strings.CutPrefix(auth, "Bearer ")
		if !bearer {
			return User{}, false
		}
		u, ok := a.hub.config.Authenticate(token)
		return User{u.Name, u.Role}, ok
	}
	c, err := r.Cookie(cookieName)
	if err != nil {
		return User{}, false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[instance.Digest(c.Value)]
	return s.User, ok && s.expires.After(time.Now())
}
func (a *api) cookie(w http.ResponseWriter, r *http.Request, user User) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c, err := r.Cookie(cookieName); err == nil {
		delete(a.sessions, instance.Digest(c.Value))
	}
	now := time.Now()
	for key, s := range a.sessions {
		if !s.expires.After(now) {
			delete(a.sessions, key)
		}
	}
	c := &http.Cookie{Name: cookieName, Path: prefix, HttpOnly: true, Secure: r.TLS != nil || strings.HasPrefix(r.Header.Get("Origin"), "https://"), SameSite: http.SameSiteStrictMode, MaxAge: -1}
	if user.Name != "" {
		c.Value = instance.Token()
		c.MaxAge = int(loginLifetime.Seconds())
		a.sessions[instance.Digest(c.Value)] = browserSession{user, now.Add(loginLifetime)}
	}
	http.SetCookie(w, c)
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		reject(w, 403, "cross-origin access denied")
		return
	}
	if len(r.URL.Path) > 1024 {
		reject(w, 414, "route too long")
		return
	}
	route := strings.TrimPrefix(r.URL.Path, prefix)
	o := operation{method: r.Method, requestID: r.Header.Get("Idempotency-Key"), query: r.URL.Query()}
	if len(o.requestID) > 256 {
		reject(w, 400, "idempotency key too long")
		return
	}
	if r.Method != "GET" {
		if r.Header.Get("X-CatDori") != "1" {
			reject(w, 403, "X-CatDori: 1 required")
			return
		}
		var err error
		o.body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
		if err != nil {
			reject(w, 413, "request body too large")
			return
		}
	}
	if r.Method == "POST" && route == "login" {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !a.allow("auth/"+host, 20) {
			w.Header().Set("Retry-After", "60")
			reject(w, 429, "too many login attempts")
			return
		}
		var creds struct{ Token string }
		if o.decode(&creds) != nil {
			reject(w, 400, "invalid login")
			return
		}
		u, ok := a.hub.config.Authenticate(creds.Token)
		if !ok {
			reject(w, 401, "invalid token")
			return
		}
		a.cookie(w, r, User{u.Name, u.Role})
		return
	}
	user, ok := a.authenticate(r)
	if !ok {
		reject(w, 401, "authentication required")
		return
	}
	if !a.allow("api/"+user.Name, 1200) {
		w.Header().Set("Retry-After", "60")
		reject(w, 429, "request rate exceeded")
		return
	}
	o.user = user
	h := a.hub
	switch {
	case route == "logout" && r.Method == "POST":
		a.cookie(w, r, User{})
		return
	case route == "snapshot" && r.Method == "GET":
		a.snapshot(w, r, user)
		return
	case route == "events" && r.Method == "GET":
		a.events(w, r)
		return
	case route == "shutdown" && r.Method == "POST":
		if user.Role != "admin" || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || a.shutdown == nil {
			reject(w, 403, "admin bearer required")
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
		a.shutdown()
		return
	}
	parts := strings.Split(route, "/")
	if len(parts) > 3 || slicesEmpty(parts) {
		reject(w, 404, "unknown route")
		return
	}
	o.resource = parts[0]
	if len(parts) > 1 {
		o.key = parts[1]
	}
	if len(parts) > 2 {
		o.action = parts[2]
	}
	var response any
	var err error
	ctx := r.Context()
	switch {
	case r.Method == "GET" && o.resource == "projects" && o.action == "issues":
		response, err = h.issues(ctx, o)
	case r.Method == "GET":
		response, err = h.queryArchived(ctx, user, o.resource, o.key, o.action, o.query.Get("archived"))
	case r.Method == "POST" || r.Method == "PATCH" || r.Method == "DELETE":
		response, err = h.mutate(ctx, o)
	default:
		reject(w, 405, "unsupported method")
		return
	}
	if err != nil {
		var p *problem
		if errors.As(err, &p) {
			reject(w, p.code, p.text)
			return
		}
		h.report("api.error", err)
		reject(w, 500, "request failed; check server logs")
		return
	}
	writeJSON(w, 200, response)
}
func slicesEmpty(parts []string) bool {
	for _, s := range parts {
		if s == "" {
			return true
		}
	}
	return false
}

// Notifications carry no secrets. A new connection always requests a fresh
// snapshot, so an invalidation missed during reconnection cannot leave stale UI.
func (a *api) events(w http.ResponseWriter, r *http.Request) {
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second, CheckOrigin: sameOrigin}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	done := make(chan struct{})
	ws.SetReadLimit(1024)
	ws.SetReadDeadline(time.Now().Add(time.Minute))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(time.Minute)) })
	go func() {
		defer close(done)
		for {
			if _, _, err := ws.NextReader(); err != nil {
				return
			}
		}
	}()
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		changed := a.hub.changes()
		if _, ok := a.authenticate(r); !ok {
			return
		}
		ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if err := ws.WriteJSON(map[string]string{"event": "invalidate"}); err != nil {
			return
		}
	wait:
		for {
			select {
			case <-done:
				return
			case <-a.root.Done():
				return
			case <-changed:
				break wait
			case <-tick.C:
				if _, ok := a.authenticate(r); !ok {
					return
				}
				if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)) != nil {
					return
				}
			}
		}
	}
}

// Cache only one bounded, user-specific serialized view per handler.
// The notification channel is replaced after every visible transaction.
// Session revocation and permissions are checked before this method.
type snapshotCache struct {
	mu         sync.Mutex
	generation <-chan struct{}
	user       User
	body       []byte
}

func (a *api) snapshot(w http.ResponseWriter, r *http.Request, user User) {
	view := &a.view
	view.mu.Lock()
	generation := a.hub.changes()
	if view.generation == generation && view.user == user && view.body != nil {
		body := view.body
		view.mu.Unlock()
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(body)
		return
	}
	value, err := a.hub.query(r.Context(), user, "snapshot", "", "")
	var body []byte
	if err == nil {
		body, err = json.Marshal(value)
	}
	if err != nil {
		view.mu.Unlock()
		if r.Context().Err() == nil {
			a.hub.report("api.snapshot", err)
		}
		reject(w, 500, "snapshot unavailable")
		return
	}
	view.body = nil
	if len(body) <= 8<<20 {
		view.user = user
		view.generation = generation
		view.body = body
	}
	view.mu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(body)
}
