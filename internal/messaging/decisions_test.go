package messaging

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type displayedCard struct {
	text    string
	buttons []button
}

// Decode the actual provider-specific body, including escaped Slack blocks.
func readDisplayedCard(t *testing.T, service string, r *http.Request) displayedCard {
	t.Helper()
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		t.Error("decision sent as attachment")
		return displayedCard{}
	}
	var m struct {
		Content, Text string
		Components    []struct {
			Components []struct {
				Label string
				ID    string `json:"custom_id"`
			}
		}
		Markup struct {
			Keyboard [][]struct {
				Text string
				Data string `json:"callback_data"`
			} `json:"inline_keyboard"`
		} `json:"reply_markup"`
		Blocks []struct {
			Type     string
			Text     struct{ Text string }
			Elements []struct {
				Text  struct{ Text string }
				Value string
			}
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		t.Error(err)
	}
	result := displayedCard{text: m.Text}
	switch service {
	case discord:
		result.text = m.Content
		for _, row := range m.Components {
			for _, item := range row.Components {
				result.buttons = append(result.buttons, button{item.Label, item.ID})
			}
		}
	case telegram:
		for _, row := range m.Markup.Keyboard {
			for _, item := range row {
				result.buttons = append(result.buttons, button{item.Text, item.Data})
			}
		}
	case slack:
		for _, block := range m.Blocks {
			if block.Type == "section" && block.Text.Text != m.Text {
				t.Error("Slack block and notification disagree")
			}
			for _, item := range block.Elements {
				result.buttons = append(result.buttons, button{item.Text.Text, item.Value})
			}
		}
	}
	return result
}

func confirmPost(w http.ResponseWriter, service string) {
	switch service {
	case discord:
		fmt.Fprint(w, `{"id":"555"}`)
	case telegram:
		fmt.Fprint(w, `{"ok":true,"result":{"message_id":555}}`)
	case slack:
		fmt.Fprint(w, `{"ok":true,"channel":"C40","ts":"555.1"}`)
	}
}

func TestRejectOnlyDialogOnWire(t *testing.T) {
	for _, service := range []string{discord, telegram, slack} {
		t.Run(service, func(t *testing.T) {
			ctx := t.Context()
			requests := []Request{}
			c := testBridge(t, service, func(_ context.Context, r Request) (Reply, error) {
				requests = append(requests, r)
				return Reply{}, nil
			})
			room, admin, op := "40", "101", "102"
			if service == slack {
				room, admin, op = "C40", "U101", "U102"
			}
			posted := make(chan displayedCard, 2)
			simulator(t, c, func(w http.ResponseWriter, r *http.Request) {
				posted <- readDisplayedCard(t, service, r)
				confirmPost(w, service)
			})
			cases := []Notice{
				{Kind: "approval", Text: strings.Repeat("😸", 945)}, // fits alone, overflows with task + dialog IDs
				{Kind: "approval", Text: "missing final line", Incomplete: true},
				{Kind: "approval", Text: "secret=private-value"},
				{Kind: "approval", Text: "first\u202esecond"},
				{Kind: "approval", Text: strings.Repeat("x", maxPayload+1)},
				{Kind: "question", Text: "pick one", Options: []string{"ok", strings.Repeat("z", 76)}},
				{Kind: "question", Text: strings.Repeat("z", 1875)},
			}
			switch service {
			case slack:
				cases = append(cases, Notice{Kind: "approval", Text: strings.Repeat("&", 700)})
			case discord:
				cases = append(cases, Notice{Kind: "approval", Text: "embedded \x60\x60\x60 fence"})
			}
			for i, m := range cases {
				id := fmt.Sprintf("dialog-%d", i)
				m.Key, m.TaskID, m.ApprovalID, m.ProjectID = id, "task", id, "project"
				must(t, c.Notify(ctx, m))
				must(t, c.Notify(ctx, m))
				process(t, c, false)
				got := receive(t, posted)
				if !strings.Contains(got.text, "dashboard") || !strings.Contains(got.text, "#/approvals/"+id) || strings.Contains(got.text, "!answer") ||
					strings.Contains(got.text, "private-value") || len(got.text) > 512 {
					t.Fatalf("case %d: unsafe or unclear guidance", i)
				}
				if process(t, c, false) != -1 {
					t.Fatal("duplicate provider delivery")
				}
				if m.Kind == "question" {
					if len(got.buttons) != 0 {
						t.Fatal("incomplete question offered choices")
					}
					continue
				}
				if len(got.buttons) != 1 || got.buttons[0].label != "Reject" {
					t.Fatalf("case %d: missing reject-only action", i)
				}
				token := got.buttons[0].value
				base, _, _ := strings.Cut(token, ":")
				for _, attempt := range []event{
					{id: id + "operator", room: room, user: op, button: token},
					{id: id + "changed", room: room, user: admin, button: base + ":1"},
				} {
					must(t, c.admit(ctx, attempt))
				}
				if process(t, c, true) != -1 {
					t.Fatal("unauthorized or modified button admitted")
				}
				before := len(requests)
				for n := range 2 {
					must(t, c.admit(ctx, event{id: fmt.Sprintf("%s-click-%d", id, n), room: room, user: admin, button: token}))
				}
				process(t, c, true)
				if process(t, c, true) != -1 || len(requests) != before+1 || requests[before].Action != "reject" || requests[before].ApprovalID != id {
					t.Fatal("reject-only button authorized a different action")
				}
			}
		})
	}
}

func TestApprovalCannotComeFromText(t *testing.T) {
	for _, txt := range []string{"!approve gate", "/approve gate", "!catdori approve gate", "!reject gate", "approve", "!answer gate approve"} {
		var r Request
		parseCommand(&r, txt, true)
		if r.Action == "approve" || r.Action == "reject" {
			t.Errorf("%q classified as an approval decision", txt)
		}
	}
}

func TestProviderCooldownSurvivesRetryLimitAndRestart(t *testing.T) {
	for _, service := range []string{discord, telegram, slack} {
		t.Run(service, func(t *testing.T) {
			ctx := t.Context()
			c := testBridge(t, service, emptyHandler)
			var writes atomic.Int32
			serve := func(w http.ResponseWriter, r *http.Request) {
				if writes.Add(1) <= maxTries {
					if service == slack {
						w.Header().Set("Retry-After", "60")
					}
					w.WriteHeader(http.StatusTooManyRequests)
					switch service {
					case telegram:
						fmt.Fprint(w, `{"ok":false,"parameters":{"retry_after":60}}`)
					case discord:
						fmt.Fprint(w, `{"retry_after":60}`)
					}
					return
				}
				confirmPost(w, service)
			}
			simulator(t, c, serve)
			for _, key := range []string{"one", "one", "two"} {
				must(t, c.Notify(ctx, Notice{Key: key, ProjectID: "project", Kind: "alert", Text: "check"}))
			}
			advance := func() {
				_, err := c.db.Exec("UPDATE msg_tx SET next_ms=0; DELETE FROM msg_cooldown")
				must(t, err)
			}
			for i := 1; i <= maxTries; i++ {
				advance()
				process(t, c, false)
				if pause := process(t, c, false); pause < 55*time.Second || int(writes.Load()) != i {
					t.Fatal("provider cooldown did not block queued work")
				}
			}
			b, err := New(c.db, testConfig(service), emptyHandler, nil)
			must(t, err)
			c = b.bots[0]
			simulator(t, c, serve)
			if pause := process(t, c, false); pause < 55*time.Second {
				t.Fatal("restart lost provider cooldown")
			}
			must(t, c.Notify(ctx, Notice{Key: "one", ProjectID: "project", Kind: "alert", Text: "check"}))
			advance()
			process(t, c, false)
			if process(t, c, false) != -1 || writes.Load() != maxTries+1 {
				t.Fatal("delivery limit or deduplication failed")
			}
			var failed, sent int
			must(t, c.db.QueryRow("SELECT sum(state='failed'),sum(state='sent') FROM msg_tx").Scan(&failed, &sent))
			if failed != 1 || sent != 1 {
				t.Fatal("missing terminal delivery receipts")
			}
		})
	}
}

func TestRecheckRejectOnlyRoleBeforeHandling(t *testing.T) {
	ctx, db := t.Context(), testDB(t)
	cfg := testConfig(telegram)
	cfg.Language = "ko"
	never := func(context.Context, Request) (Reply, error) {
		t.Fatal("revoked administrator's queued callback reached handler")
		return Reply{}, nil
	}
	b, err := New(db, cfg, never, nil)
	must(t, err)
	c := b.bots[0]
	p := post{destination: destination{Room: "10"}}
	m := outgoing{Notice: Notice{Kind: "approval", TaskID: "task", ApprovalID: "dialog", Incomplete: true}}
	must(t, c.card(ctx, c.rooms["10"], "event", m, &p))
	if len(p.buttons) != 1 || p.buttons[0].label != "거절" || !strings.Contains(p.text, "대시보드") {
		t.Fatal("Korean dashboard referral or reject action missing")
	}
	must(t, c.admit(ctx, event{id: "cb", user: "101", room: "10", button: p.buttons[0].value}))
	cfg.Telegram.Routes[0].Users["101"] = "operator"
	b, err = New(db, cfg, never, nil)
	must(t, err)
	if process(t, b.bots[0], true) != 0 {
		t.Fatal("expected a queued callback before revocation")
	}
	var state string
	must(t, db.QueryRow("SELECT state FROM msg_rx").Scan(&state))
	if state != "dropped" {
		t.Fatal("revoked callback was not dropped")
	}
}
