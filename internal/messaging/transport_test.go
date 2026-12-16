package messaging

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// All provider traffic, including WebSocket, callback and file URLs, goes to
// a TLS loopback listener with a test-only trusted certificate.
func simulator(t *testing.T, c *client, h http.HandlerFunc) {
	t.Helper()
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	roots := x509.NewCertPool()
	roots.AddCert(s.Certificate())
	tlsConfig := &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"}
	dial := func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", s.Listener.Addr().String())
	}
	tr := &http.Transport{DialContext: dial, TLSClientConfig: tlsConfig}
	t.Cleanup(tr.CloseIdleConnections)
	c.http.Transport = tr
	c.dialer = &websocket.Dialer{NetDialContext: dial, TLSClientConfig: tlsConfig, HandshakeTimeout: 3 * time.Second}
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("simulator timed out")
	}
	var zero T
	return zero
}

func decode(t *testing.T, r *http.Request) object {
	t.Helper()
	var m object
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		t.Errorf("decode request: %v", err)
	}
	return m
}

func send(ws *websocket.Conn, op int, event string, seq int, data object) error {
	return ws.WriteJSON(object{"op": op, "t": event, "s": seq, "d": data})
}

func TestDiscordGatewayResumeForumAndApproval(t *testing.T) {
	var got []Request
	c := testBridge(t, discord, func(_ context.Context, p Request) (Reply, error) {
		got = append(got, p)
		if p.Action == "create" {
			return Reply{TaskID: "job", Text: "created"}, nil
		}
		return Reply{}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var connections atomic.Int32
	var choice atomic.Value
	var ack atomic.Bool
	simulator(t, c, func(w http.ResponseWriter, r *http.Request) {
		if websocket.IsWebSocketUpgrade(r) {
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer ws.Close()
			ws.SetReadDeadline(time.Now().Add(5 * time.Second))
			send(ws, 10, "", 0, object{"heartbeat_interval": 40000})
			var start struct {
				Op int `json:"op"`
				D  struct {
					Session string `json:"session_id"`
					Seq     int    `json:"seq"`
					Token   string `json:"token"`
				} `json:"d"`
			}
			if err := ws.ReadJSON(&start); err != nil {
				t.Error(err)
				return
			}
			if start.D.Token != c.token {
				t.Error("wrong gateway credential")
			}
			message := object{"id": "123", "type": 0, "channel_id": "10", "content": "!task test", "author": object{"id": "101"}}
			if connections.Add(1) == 1 {
				if start.Op != 2 {
					t.Error("missing identify")
				}
				send(ws, 0, "READY", 1, object{"session_id": "saved", "resume_gateway_url": "wss://resume.discord.gg"})
				send(ws, 0, "MESSAGE_CREATE", 2, message)
				send(ws, 1, "", 0, nil)
				var heartbeat object
				if err := ws.ReadJSON(&heartbeat); err != nil || heartbeat["op"] != float64(1) {
					t.Error("no heartbeat")
				}
				send(ws, 11, "", 0, nil)
				send(ws, 7, "", 0, nil)
			} else {
				if start.Op != 6 || start.D.Session != "saved" || start.D.Seq != 2 || r.Host != "resume.discord.gg" {
					t.Error("wrong resume state")
				}
				send(ws, 0, "MESSAGE_CREATE", 3, message)
				send(ws, 0, "RESUMED", 4, nil)
				value, _ := choice.Load().(string)
				send(ws, 0, "INTERACTION_CREATE", 5, object{
					"id": "900", "type": 3, "channel_id": "333", "token": "interactive-fixture",
					"member": object{"user": object{"id": "101"}}, "data": object{"custom_id": value},
				})
				send(ws, 0, "MESSAGE_CREATE", 6, object{"id": "999", "type": 0, "channel_id": "333", "content": "!status", "author": object{"id": "103"}})
				send(ws, 9, "", 0, nil)
			}
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v10/interactions/") {
			payload := decode(t, r)
			if r.Header.Get("Authorization") != "" || payload["type"] != float64(6) {
				t.Error("wrong callback acknowledgement")
			}
			ack.Store(true)
			w.WriteHeader(204)
			return
		}
		if r.Header.Get("Authorization") != "Bot "+c.token {
			t.Error("missing bot auth")
		}
		switch r.URL.Path {
		case "/api/v10/gateway/bot":
			fmt.Fprint(w, `{"url":"wss://gateway.discord.gg"}`)
		case "/api/v10/channels/20":
			fmt.Fprint(w, `{"type":15,"flags":16}`)
		case "/api/v10/channels/20/threads":
			m := decode(t, r)
			if m["message"] == nil || !reflect.DeepEqual(m["applied_tags"], []any{"222"}) {
				t.Error("wrong forum post")
			}
			fmt.Fprint(w, `{"id":"333","parent_id":"20"}`)
		case "/api/v10/channels/10/messages":
			if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
				f, meta, err := r.FormFile("files[0]")
				if err != nil {
					t.Error(err)
					return
				}
				defer f.Close()
				data, _ := io.ReadAll(f)
				if meta.Filename != "proof.txt" || string(data) != "proof" || r.FormValue("payload_json") == "" {
					t.Error("invalid Discord file")
				}
			} else {
				m := decode(t, r)
				if m["content"] != "created" || m["enforce_nonce"] != true || m["allowed_mentions"] == nil {
					t.Error("invalid receipt")
				}
			}
			fmt.Fprint(w, `{"id":"555"}`)
		case "/api/v10/channels/333/messages":
			var card struct {
				Rows []struct {
					Buttons []struct {
						ID string `json:"custom_id"`
					} `json:"components"`
				} `json:"components"`
			}
			if json.NewDecoder(r.Body).Decode(&card) != nil || len(card.Rows) != 1 || len(card.Rows[0].Buttons) != 2 {
				t.Error("invalid Discord approval")
				return
			}
			choice.Store(card.Rows[0].Buttons[1].ID)
			fmt.Fprint(w, `{"id":"666"}`)
		default:
			t.Errorf("unexpected Discord route %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})
	var session discordSession
	if f := c.gateway(ctx, &session); f == nil || session.id != "saved" {
		t.Fatal("missing Discord resume information")
	}
	process(t, c, true)
	process(t, c, false)
	process(t, c, false)
	must(t, c.Notify(ctx, Notice{Kind: "approval", TaskID: "job", ApprovalID: "gate", ProjectID: "project", Text: "continue?"}))
	process(t, c, false)
	if f := c.gateway(ctx, &session); f == nil || session.id != "" || !ack.Load() {
		t.Fatal("invalid Discord session recovery")
	}
	for process(t, c, true) >= 0 {
	}
	if len(got) != 3 || got[0].Action != "create" || got[1].Action != "reject" || got[2].Action != "status" || got[2].TaskID != "job" {
		t.Fatalf("bad gateway actions %+v", got)
	}
	if f := c.discordPost(ctx, post{destination: destination{Room: "10"}, file: []byte("proof"), filename: "proof.txt"}); f != nil {
		t.Fatal(f)
	}
}

func TestTelegramPollingTopicAndDelivery(t *testing.T) {
	requests := make(chan Request, 8)
	c := testBridge(t, telegram, func(_ context.Context, p Request) (Reply, error) {
		requests <- p
		switch p.Action {
		case "create":
			return Reply{TaskID: "job", Text: "queued"}, nil
		case "artifact":
			return Reply{File: &File{Name: "result.txt", Data: []byte("result")}}, nil
		}
		return Reply{}, nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	topic := make(chan struct{}, 1)
	callback := make(chan string, 1)
	delivered := make(chan struct{}, 1)
	var ack atomic.Bool
	var cursor atomic.Int64
	simulator(t, c, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || !strings.HasPrefix(r.URL.Path, "/bot"+c.token+"/") {
			t.Error("bad Telegram auth")
		}
		method := strings.TrimPrefix(r.URL.Path, "/bot"+c.token+"/")
		fmt.Fprint(w, `{"ok":true,"result":`)
		switch method {
		case "getMe":
			fmt.Fprint(w, `{"id":789,"is_bot":true,"username":"CatBot"}`)
		case "getWebhookInfo":
			fmt.Fprint(w, `{"url":""}`)
		case "getUpdates":
			m := decode(t, r)
			offset, _ := m["offset"].(float64)
			cursor.Store(int64(offset))
			switch int(offset) {
			case 0:
				fmt.Fprintf(w, `[
				 {"update_id":8,"message":{"message_id":88,"date":%d,"chat":{"id":10},"from":{"id":101},"text":"/task@OtherBot no"}},
				 {"update_id":9,"message":{"message_id":89,"date":%d,"chat":{"id":10},"from":{"id":101},"text":"/task@CatBot test"}}
				]`, time.Now().Unix(), time.Now().Unix())
			case 10:
				select {
				case data := <-callback:
					fmt.Fprintf(w, `[
					 {"update_id":10,"callback_query":{"id":"cb","data":"%s","from":{"id":101},"message":{"chat":{"id":-10020},"message_id":777,"message_thread_id":1234,"is_topic_message":true}}},
					 {"update_id":11,"message":{"message_id":778,"date":%d,"chat":{"id":-10020},"from":{"id":101},"text":"!artifact","message_thread_id":1234,"is_topic_message":true}}
					]`, data, time.Now().Unix())
				case <-ctx.Done():
					return
				}
			case 12:
				<-ctx.Done()
				return
			default:
				t.Errorf("bad Telegram cursor %g", offset)
			}
		case "createForumTopic":
			if decode(t, r)["chat_id"] != float64(-10020) {
				t.Error("wrong Telegram work chat")
			}
			fmt.Fprint(w, `{"message_thread_id":1234}`)
			topic <- struct{}{}
		case "sendMessage":
			var m struct {
				Chat   int64  `json:"chat_id"`
				Thread int64  `json:"message_thread_id"`
				Text   string `json:"text"`
				Markup struct {
					Keyboard [][]struct {
						Data string `json:"callback_data"`
					} `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
				t.Error(err)
			}
			if m.Text != "queued" {
				if m.Chat != -10020 || m.Thread != 1234 || len(m.Markup.Keyboard) != 2 {
					t.Error("invalid Telegram question")
					return
				}
				callback <- m.Markup.Keyboard[1][0].Data
			}
			fmt.Fprint(w, `{"message_id":777}`)
		case "answerCallbackQuery":
			if decode(t, r)["callback_query_id"] != "cb" {
				t.Error("bad callback")
			}
			ack.Store(true)
			fmt.Fprint(w, "true")
		case "sendDocument":
			f, meta, err := r.FormFile("document")
			if err != nil {
				t.Error(err)
				return
			}
			defer f.Close()
			data, _ := io.ReadAll(f)
			if meta.Filename != "result.txt" || string(data) != "result" || r.FormValue("message_thread_id") != "1234" || r.FormValue("chat_id") != "-10020" {
				t.Error("wrong Telegram upload")
			}
			fmt.Fprint(w, `{"message_id":779}`)
			delivered <- struct{}{}
		default:
			t.Errorf("unexpected Telegram method %s", method)
		}
		fmt.Fprint(w, "}")
	})
	done := make(chan bool, 1)
	go func() { c.Run(ctx); done <- true }()
	defer func() { cancel(); receive(t, done) }()
	if r := receive(t, requests); r.Action != "create" || r.Text != "test" {
		t.Fatal("wrong Telegram command")
	}
	receive(t, topic)
	must(t, c.Notify(ctx, Notice{ProjectID: "project", TaskID: "job", Kind: "question", ApprovalID: "q", Text: "선택", Options: []string{"가", "나"}}))
	if r := receive(t, requests); r.Action != "answer" || r.ApprovalID != "q" || r.Text != "나" {
		t.Fatalf("wrong answer %+v", r)
	}
	if r := receive(t, requests); r.Action != "artifact" || r.TaskID != "job" {
		t.Fatal("missing task binding")
	}
	receive(t, delivered)
	if !c.Status()[0].Connected || !ack.Load() || cursor.Load() != 12 {
		t.Fatal("poll loop did not reach expected state")
	}
}

func TestSlackSocketThreadButtonsUpload(t *testing.T) {
	var requests []Request
	c := testBridge(t, slack, func(_ context.Context, p Request) (Reply, error) {
		requests = append(requests, p)
		if p.Action == "create" {
			return Reply{TaskID: "job", Text: "queued"}, nil
		}
		if p.Action == "artifact" {
			return Reply{File: &File{Name: "proof.txt", Data: []byte("proof")}}, nil
		}
		return Reply{}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var completed atomic.Bool
	var button atomic.Value
	var sockets atomic.Int32
	simulator(t, c, func(w http.ResponseWriter, r *http.Request) {
		if websocket.IsWebSocketUpgrade(r) {
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				t.Error(err)
				return
			}
			defer ws.Close()
			ws.SetReadDeadline(time.Now().Add(5 * time.Second))
			ws.WriteJSON(object{"type": "hello"})
			write := func(id, kind string, data object) {
				ws.WriteJSON(object{"type": kind, "envelope_id": id, "payload": data})
				var ack object
				if err := ws.ReadJSON(&ack); err != nil || ack["envelope_id"] != id {
					t.Error("missing Slack ack")
				}
			}
			if sockets.Add(1) == 1 {
				event := object{"type": "message", "user": "U101", "channel": "C10", "ts": fmt.Sprintf("%d.002", time.Now().Unix()), "text": "<@U789> !task fix"}
				write("cross-team", "events_api", object{"team_id": "T999", "event": event})
				write("one", "events_api", object{"team_id": "T001", "event": event})
				event["type"] = "app_mention"
				write("repeat", "events_api", object{"team_id": "T001", "event": event})
			} else {
				value, _ := button.Load().(string)
				write("two", "interactive", object{"team": object{"id": "T001"}, "channel": object{"id": "C20"},
					"user": object{"id": "U101"}, "message": object{"thread_ts": "200.111"}, "actions": []object{{"value": value}}})
				write("three", "events_api", object{"team_id": "T001", "event": object{
					"type": "message", "user": "U101", "channel": "C20", "thread_ts": "200.111", "ts": fmt.Sprintf("%d.222", time.Now().Unix()), "text": "!artifact",
				}})
			}
			ws.WriteJSON(object{"type": "disconnect"})
			return
		}
		want := "Bearer " + c.token
		if r.URL.Path == "/api/apps.connections.open" {
			want = "Bearer " + c.appToken
		}
		if r.Host == "files.slack.com" {
			want = ""
		}
		if r.Header.Get("Authorization") != want {
			t.Error("Slack token sent to wrong endpoint")
		}
		switch r.URL.Path {
		case "/api/auth.test":
			fmt.Fprint(w, `{"ok":true,"team_id":"T001","user_id":"U789"}`)
		case "/api/apps.connections.open":
			fmt.Fprint(w, `{"ok":true,"url":"wss://wss-primary.slack.com/link?ticket=fake"}`)
		case "/api/chat.postMessage":
			var m struct {
				Channel string `json:"channel"`
				Thread  string `json:"thread_ts"`
				Blocks  []struct {
					Buttons []struct {
						Value string `json:"value"`
					} `json:"elements"`
				} `json:"blocks"`
			}
			if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
				t.Error(err)
			}
			if m.Thread != "" {
				if m.Thread != "200.111" || m.Channel != "C20" || len(m.Blocks) != 2 || len(m.Blocks[1].Buttons) != 2 {
					t.Error("invalid Slack buttons")
					return
				}
				button.Store(m.Blocks[1].Buttons[0].Value)
			}
			fmt.Fprintf(w, `{"ok":true,"channel":"%s","ts":"200.111"}`, m.Channel)
		case "/api/files.getUploadURLExternal":
			if r.FormValue("length") != "5" || r.FormValue("filename") != "proof.txt" {
				t.Error("bad upload request")
			}
			fmt.Fprint(w, `{"ok":true,"file_id":"F001","upload_url":"https://files.slack.com/upload/v1/local"}`)
		case "/upload/v1/local":
			if data, err := io.ReadAll(r.Body); err != nil || string(data) != "proof" {
				t.Error("wrong file content")
			}
			fmt.Fprint(w, "OK")
		case "/api/files.completeUploadExternal":
			m := decode(t, r)
			if m["thread_ts"] != "200.111" || m["channel_id"] != "C20" {
				t.Error("wrong file destination")
			}
			completed.Store(true)
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Errorf("unexpected Slack route %s", r.URL.Path)
		}
	})
	if f := c.socketMode(ctx); f == nil || f.reason != "Slack socket disconnected" {
		t.Fatalf("bad Socket Mode %v", f)
	}
	process(t, c, true)
	if process(t, c, true) != -1 {
		t.Fatal("Slack duplicated event")
	}
	process(t, c, false)
	process(t, c, false)
	must(t, c.Notify(ctx, Notice{Key: "gate", ProjectID: "project", TaskID: "job", ApprovalID: "decision", Kind: "approval", Text: "continue?"}))
	process(t, c, false)
	if f := c.socketMode(ctx); f == nil || f.reason != "Slack socket disconnected" {
		t.Fatalf("bad Slack reconnect %v", f)
	}
	for process(t, c, true) >= 0 {
	}
	process(t, c, false)
	if len(requests) != 3 || requests[1].Action != "approve" || requests[2].Action != "artifact" || requests[2].TaskID != "job" || !completed.Load() {
		t.Fatalf("bad Slack events: %+v", requests)
	}
}

func TestStrictURLsAndRefusedRedirect(t *testing.T) {
	for _, u := range []string{
		"ws://gateway.discord.gg", "wss://other.example/discord.gg", "wss://discord.gg.example",
		"wss://user@discord.gg", "wss://discord.gg:8443", "wss://discord.gg#fragment",
	} {
		if validServiceURL(u, "wss", "discord.gg") {
			t.Fatalf("accepted %s", u)
		}
	}
	c := testBridge(t, slack, emptyHandler)
	simulator(t, c, func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "slack.com" {
			t.Error("redirected bot token")
		}
		http.Redirect(w, r, "https://other.example/", 307)
	})
	if f := c.call(t.Context(), "POST", "/auth.test", object{}, nil, false); f == nil || f.retry || strings.Contains(f.Error(), c.token) {
		t.Fatal("unsafe redirect handling")
	}
}
