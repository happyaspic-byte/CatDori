package messaging

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "hub.db"))
	must(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec("PRAGMA journal_mode=WAL")
	must(t, err)
	return db
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func testConfig(service string) Config {
	r := Route{ProjectID: "project", Main: "10", Work: "20", Ops: "30", Alerts: "40",
		Users: map[string]string{"101": "admin", "102": "operator", "103": "viewer"}}
	switch service {
	case telegram:
		r.Work = "-10020"
		r.Topics = true
		return Config{Telegram: &Bot{Token: "123456:telegram-test-credential", Routes: []Route{r}}}
	case slack:
		r.Main, r.Work, r.Ops, r.Alerts = "C10", "C20", "C30", "C40"
		r.Users = map[string]string{"U101": "admin", "U102": "operator", "U103": "viewer"}
		return Config{Slack: &Bot{Token: "xoxb-local-fixture", AppToken: "xapp-local-fixture", Routes: []Route{r}}}
	default:
		r.ForumTags = []string{"222"}
		return Config{Discord: &Bot{Token: "discord-local-fixture", Routes: []Route{r}}}
	}
}

func emptyHandler(context.Context, Request) (Reply, error) { return Reply{}, nil }

func testBridge(t *testing.T, service string, h Handler) *client {
	t.Helper()
	b, err := New(testDB(t), testConfig(service), h, nil)
	must(t, err)
	return b.bots[0]
}

func process(t *testing.T, c *client, command bool) time.Duration {
	t.Helper()
	if command {
		d, err := c.command(t.Context())
		must(t, err)
		return d
	}
	d, err := c.transmit(t.Context())
	must(t, err)
	return d
}

func TestConfig(t *testing.T) {
	for _, service := range []string{discord, telegram, slack} {
		cfg := testConfig(service)
		must(t, cfg.Validate())
		bot := cfg.bots()[service]
		bot.Routes[0].Users = nil
		if cfg.Validate() == nil {
			t.Fatal("empty users admitted")
		}
		cfg = testConfig(service)
		bot = cfg.bots()[service]
		conflict := bot.Routes[0]
		conflict.ProjectID = "another"
		bot.Routes = append(bot.Routes, conflict)
		if cfg.Validate() == nil {
			t.Fatal("project collision admitted")
		}
		cfg = testConfig(service)
		bot = cfg.bots()[service]
		bot.Token = "invalid\nbot-token"
		if cfg.Validate() == nil {
			t.Fatal("unsafe token admitted")
		}
	}
	must(t, (Config{}).Validate())
}

func TestRolesAndReplay(t *testing.T) {
	var got []Request
	ctx := t.Context()
	c := testBridge(t, discord, func(_ context.Context, r Request) (Reply, error) {
		got = append(got, r)
		return Reply{}, nil
	})
	for i, test := range []struct{ user, room, text, action, task string }{
		{"999", "10", "!task admin", "", ""},
		{"101", "99", "!task admin", "", ""},
		{"103", "10", "!task remove", "", ""},
		{"103", "10", "!status", "status", ""},
		{"102", "10", "!answer ask yes", "", ""},
		{"102", "10", "/task compose", "create", ""},
		{"101", "10", "!pause a", "pause", "a"},
		{"101", "20", "!resume b", "resume", "b"},
		{"101", "30", "!cancel c", "cancel", "c"},
		{"101", "40", "!retry d", "retry", "d"},
		{"101", "10", "!model d provider/model high", "model", "d"},
		{"101", "10", "!answer dialog no", "answer", ""},
		{"101", "10", "!approve dialog", "", ""},
		{"101", "10", "approve dialog", "chat", ""},
		{"101", "20", "untrusted commands", "", ""},
		{"101", "10", "hello", "chat", ""},
	} {
		before := len(got)
		e := event{id: fmt.Sprint(i + 1), user: test.user, room: test.room, text: test.text}
		must(t, c.admit(ctx, e))
		must(t, c.admit(ctx, e))
		process(t, c, true)
		must(t, c.admit(ctx, e))
		if process(t, c, true) != -1 {
			t.Fatalf("%d replay reached queue", i)
		}
		if test.action == "" {
			if len(got) != before {
				t.Fatalf("%d unauthorized handler", i)
			}
			continue
		}
		if len(got) != before+1 {
			t.Fatalf("%d did not reach handler", i)
		}
		r := got[before]
		if r.Action != test.action || r.TaskID != test.task || r.ProjectID != "project" || r.UserID != test.user || r.Key == "" || r.Conversation == "" {
			t.Fatalf("wrong request %+v", r)
		}
	}
	must(t, c.admit(ctx, event{id: "late", user: "101", room: "10", text: "!cancel a", sent: time.Now().Add(-6 * time.Minute)}))
	if process(t, c, true) != -1 {
		t.Fatal("stale cancellation accepted")
	}
}

func TestQueueRecheckAndCrash(t *testing.T) {
	db, ctx := testDB(t), t.Context()
	count := 0
	h := func(context.Context, Request) (Reply, error) { count++; return Reply{}, nil }
	cfg := testConfig(telegram)
	b, err := New(db, cfg, h, nil)
	must(t, err)
	c := b.bots[0]
	for _, id := range []string{"1", "2", "3"} {
		must(t, c.admit(ctx, event{id: id, user: "102", room: "10", text: "!task work"}))
	}
	_, err = db.Exec("UPDATE msg_rx SET state='active' WHERE rowid=1")
	must(t, err)
	for _, key := range []string{"one", "two"} {
		must(t, b.Notify(ctx, Notice{Key: key, Kind: "alert", Text: "offline", ProjectID: "project"}))
	}
	_, err = db.Exec("UPDATE msg_tx SET state='active' WHERE rowid=1")
	must(t, err)
	cfg.Telegram.Routes[0].Users["102"] = "viewer"
	b, err = New(db, cfg, h, nil)
	must(t, err)
	c = b.bots[0]
	for process(t, c, true) >= 0 {
	}
	if count != 0 {
		t.Fatal("executed revoked or ambiguous command")
	}
	for _, table := range []string{"msg_rx", "msg_tx"} {
		var n int
		must(t, db.QueryRow("SELECT count(*) FROM "+table+" WHERE state='unknown' AND body IS NULL").Scan(&n))
		if n != 1 {
			t.Fatalf("%s missing interrupted record", table)
		}
	}
	cfg.Telegram.Routes[0].Main = "90"
	b, err = New(db, cfg, h, nil)
	must(t, err)
	c = b.bots[0]
	c.http.Transport = rejectNetwork{t}
	process(t, c, false)
	if process(t, c, false) != -1 {
		t.Fatal("stale delivery persisted")
	}
}

type rejectNetwork struct{ t *testing.T }

func (r rejectNetwork) RoundTrip(*http.Request) (*http.Response, error) {
	r.t.Error("unexpected network call")
	return nil, errors.New("forbidden")
}

func TestBoundButtonConcurrentReplay(t *testing.T) {
	ctx := t.Context()
	var got []Request
	c := testBridge(t, telegram, func(_ context.Context, r Request) (Reply, error) { got = append(got, r); return Reply{}, nil })
	p := post{destination: destination{Room: "10"}}
	m := outgoing{Notice: Notice{TaskID: "task", Kind: "approval", ApprovalID: "dialog", Text: "Proceed?"}}
	must(t, c.card(ctx, c.rooms["10"], "first", m, &p))
	if len(p.buttons) != 2 {
		t.Fatal("missing buttons")
	}
	e := event{id: "click", room: "10", user: "101", button: p.buttons[0].value}
	for _, wrong := range []event{
		{id: "operator", room: "10", user: "102", button: e.button},
		{id: "other", room: "30", user: "101", button: e.button},
		{id: "wrong-thread", room: "10", thread: "9", user: "101", button: e.button},
		{id: "malformed", room: "10", user: "101", button: "approve:1"},
	} {
		must(t, c.admit(ctx, wrong))
	}
	if process(t, c, true) != -1 {
		t.Fatal("accepted forged or unauthorized click")
	}
	var g sync.WaitGroup
	for i := range 12 {
		g.Go(func() {
			button := e
			button.id += fmt.Sprint(i)
			if err := c.admit(ctx, button); err != nil {
				t.Error(err)
			}
		})
	}
	g.Wait()
	process(t, c, true)
	if process(t, c, true) != -1 || len(got) != 1 || got[0].Action != "approve" || got[0].ApprovalID != "dialog" || got[0].TaskID != "task" {
		t.Fatalf("invalid clicks: %+v", got)
	}
}

func TestRateLimitAndAmbiguousWrite(t *testing.T) {
	c := testBridge(t, discord, emptyHandler)
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		posts++
		switch posts {
		case 1:
			w.WriteHeader(429)
			fmt.Fprint(w, `{"retry_after":5}`)
		case 2:
			w.WriteHeader(503)
			fmt.Fprint(w, c.token)
		}
	}))
	defer srv.Close()
	c.api = srv.URL
	ctx := t.Context()
	for range 3 {
		must(t, c.Notify(ctx, Notice{Key: "db-event", ProjectID: "project", Kind: "result", Text: c.token}))
	}
	if delay := process(t, c, false); delay < 5*time.Second {
		t.Fatal("retry_after ignored")
	}
	if delay := process(t, c, false); delay <= 0 {
		t.Fatal("backoff skipped")
	}
	_, err := c.db.Exec("UPDATE msg_tx SET next_ms=0; DELETE FROM msg_cooldown")
	must(t, err)
	process(t, c, false)
	if process(t, c, false) != -1 || posts != 2 {
		t.Fatal("replayed unconfirmed write")
	}
	var tries int
	must(t, c.db.QueryRow("SELECT tries FROM msg_tx WHERE state='unknown' AND body IS NULL").Scan(&tries))
	if tries != 2 || strings.Contains(c.Status()[0].LastDeliveryError, c.token) {
		t.Fatal("invalid retry or error disclosure")
	}
}

func TestRedactionAndArtifacts(t *testing.T) {
	cfg := testConfig(slack)
	secret := cfg.Slack.Token
	h := func(_ context.Context, p Request) (Reply, error) {
		if strings.Contains(p.Text, secret) {
			t.Fatal("leaked raw token to handler")
		}
		if p.Action == "chat" {
			return Reply{}, errors.New("never print " + secret)
		}
		return Reply{Text: secret, File: &File{Name: "../etc/test.log", Data: []byte("password=hidden " + secret)}}, nil
	}
	logs := []string{}
	b, err := New(testDB(t), cfg, h, func(s string) { logs = append(logs, s) })
	must(t, err)
	c := b.bots[0]
	for i, text := range []string{"hi " + secret, "!artifact x"} {
		must(t, c.admit(t.Context(), event{id: fmt.Sprint(i), room: "C10", user: "U101", text: text}))
		process(t, c, true)
	}
	var raw, data []byte
	must(t, c.db.QueryRow("SELECT body,file FROM msg_tx WHERE file IS NOT NULL").Scan(&raw, &data))
	var m outgoing
	must(t, json.Unmarshal(raw, &m))
	if m.FileName != "test.log" || bytes.Contains(data, []byte("hidden")) ||
		strings.Contains(strings.Join(logs, "")+string(raw)+string(data), secret) {
		t.Fatal("unmasked response")
	}
	if prefix("한글😸", 3) != "한글" {
		t.Fatal("split surrogate")
	}
}

func TestChatOriginRouting(t *testing.T) {
	ctx, db := t.Context(), testDB(t)
	cfg := testConfig(discord)
	cfg.Telegram = testConfig(telegram).Telegram
	b, err := New(db, cfg, func(context.Context, Request) (Reply, error) {
		return Reply{TaskID: "chat"}, nil
	}, nil)
	must(t, err)
	d, tg := b.bots[0], b.bots[1]
	n := Notice{ProjectID: "project", TaskID: "chat", Kind: "result", ChatOrigin: true, Text: "private"}
	must(t, b.Notify(ctx, n))
	for _, c := range b.bots {
		c.http.Transport = rejectNetwork{t}
		if process(t, c, false) != 0 {
			t.Fatal("unbound chat produced a delivery")
		}
	}
	var nSuppressed int
	must(t, db.QueryRow("SELECT count(*) FROM msg_tx WHERE state='suppressed' AND body IS NULL").Scan(&nSuppressed))
	if nSuppressed != 2 {
		t.Fatal("missing suppression receipts")
	}
	must(t, d.admit(ctx, event{id: "111", user: "101", room: "10", text: "question"}))
	process(t, d, true)
	for _, tc := range []struct {
		client *client
		notice Notice
		room   string
	}{
		{d, n, "10"},
		{tg, n, ""},
		{d, Notice{Kind: "ops"}, "30"},
		{d, Notice{Kind: "alert"}, "40"},
	} {
		dst, err := tc.client.target(ctx, tc.client.rooms["10"], outgoing{Notice: tc.notice})
		must(t, err)
		if dst.Room != tc.room {
			t.Fatalf("%s %s destination = %q, want %q", tc.client.service, tc.notice.Kind, dst.Room, tc.room)
		}
	}
}

func TestFileBudgetStillCompletesCommand(t *testing.T) {
	c := testBridge(t, discord, func(context.Context, Request) (Reply, error) {
		return Reply{File: &File{Name: "output.txt", Data: []byte("result")}}, nil
	})
	_, err := c.db.Exec("INSERT INTO msg_tx(key,service,scope,arrived,file) VALUES('full',?,?,0,zeroblob(?))",
		c.service, c.rooms["10"].key, 32<<20)
	must(t, err)
	must(t, c.admit(t.Context(), event{id: "1", room: "10", user: "101", text: "!artifact task"}))
	process(t, c, true)
	var state string
	var raw []byte
	must(t, c.db.QueryRow("SELECT state FROM msg_rx").Scan(&state))
	must(t, c.db.QueryRow("SELECT body FROM msg_tx WHERE file IS NULL").Scan(&raw))
	var result outgoing
	must(t, json.Unmarshal(raw, &result))
	if state != "done" || result.FileName != "" || !strings.Contains(result.Text, "queue full") {
		t.Fatal("file limit left an uncompleted artifact request")
	}
}

func TestProviderAndQueueAgeShareControlDeadline(t *testing.T) {
	c := testBridge(t, telegram, func(context.Context, Request) (Reply, error) {
		t.Fatal("expired command ran")
		return Reply{}, nil
	})
	sent := time.Now().Add(-4 * time.Minute)
	must(t, c.admit(t.Context(), event{id: "1", room: "10", user: "101", text: "!pause task", sent: sent}))
	var deadline int64
	must(t, c.db.QueryRow("SELECT json_extract(body,'$.ControlExpires') FROM msg_rx").Scan(&deadline))
	if deadline != sent.Add(5*time.Minute).UnixMilli() {
		t.Fatal("provider age did not count toward deadline")
	}
	_, err := c.db.Exec("UPDATE msg_rx SET body=json_set(body,'$.ControlExpires',1)")
	must(t, err)
	process(t, c, true)
	var raw []byte
	must(t, c.db.QueryRow("SELECT body FROM msg_tx").Scan(&raw))
	if !bytes.Contains(raw, []byte("expired")) {
		t.Fatal("missing command expiration message")
	}
}

func TestPerActorIntakeLimit(t *testing.T) {
	c := testBridge(t, telegram, emptyHandler)
	for i := range 31 {
		must(t, c.admit(t.Context(), event{id: fmt.Sprint(i), room: "10", user: "101", text: "!status"}))
	}
	must(t, c.admit(t.Context(), event{id: "other", room: "10", user: "102", text: "!status"}))
	var total, first int
	must(t, c.db.QueryRow("SELECT count(*),sum(actor='101') FROM msg_rx").Scan(&total, &first))
	if total != 31 || first != 30 {
		t.Fatalf("queued total=%d, actor=%d", total, first)
	}
}

func TestProviderRetryAfterHTTPDate(t *testing.T) {
	c := testBridge(t, telegram, emptyHandler)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", time.Now().Add(48*time.Hour).UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	c.api = srv.URL
	f := c.call(t.Context(), "POST", "/sendMessage", object{}, nil, true)
	if f == nil || !f.retry || f.after < 47*time.Hour {
		t.Fatal("HTTP-date retry delay ignored")
	}
}
