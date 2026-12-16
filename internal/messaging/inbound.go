package messaging

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// event is deliberately narrower than any provider's JSON payload. Callback
// tokens, file URLs, display names and embedded messages never enter the inbox.
type event struct {
	id, user, room, thread string
	text, button           string
	sent                   time.Time
}

type destination struct {
	Room   string
	Thread string
}

type incoming struct {
	Request
	destination
	ControlExpires int64 `json:",omitempty"`
}

func split(text string) (string, string) {
	s := strings.TrimSpace(text)
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

func (b *Bridge) help() string {
	return b.local(
		"Send a message for chat. Start a task with !task <brief>.\n!status [task] · !pause <task> · !resume <task> · !cancel <task> · !retry <task> · !artifact <task>\n!model <task> <provider/model> [thinking]\nUse the buttons for approvals. Answer questions with !answer <id> <answer>.",
		"일반 메시지는 대화로 처리합니다. !task <내용>으로 독립 작업을 시작하세요.\n!status [작업] · !pause <작업> · !resume <작업> · !cancel <작업> · !retry <작업> · !artifact <작업>\n!model <작업> <제공자/모델> [사고 수준]\n승인은 버튼으로 처리하고 질문에는 !answer <ID> <답변>으로 답하세요.")
}

// Credentials, authority and project selection never come from the message.
// Approve and reject are intentionally absent from the text grammar.
func parseCommand(r *Request, text string, plain bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if text[0] != '/' && text[0] != '!' {
		if plain {
			r.Action, r.Text = "chat", text
		}
		return
	}
	cmd, args := split(text[1:])
	if cmd == "catdori" {
		cmd, args = split(args)
	}
	cmd = strings.ToLower(cmd)
	switch cmd {
	case "task":
		if args != "" {
			r.Action, r.Text, r.TaskID = "create", args, ""
		}
	case "status", "pause", "resume", "cancel", "retry", "artifact":
		if args != "" {
			if !idChars.MatchString(args) {
				break
			}
			r.TaskID = args
		}
		if r.TaskID != "" || cmd == "status" {
			r.Action = cmd
		}
	case "model":
		task, selector := split(args)
		if idChars.MatchString(task) && selector != "" {
			if task == "here" {
				task = r.TaskID
			}
			r.Action, r.TaskID, r.Text = "model", task, selector
		}
	case "answer":
		id, answer := split(args)
		if idChars.MatchString(id) && answer != "" {
			r.Action, r.ApprovalID, r.Text = "answer", id, answer
		}
	}
	if r.Action == "" {
		r.Action = "help"
	}
}

func permitted(role, action string) bool {
	switch action {
	case "status", "help":
		return validRole(role)
	case "chat", "create", "pause", "resume", "cancel", "retry", "model", "artifact":
		return role == "operator" || role == "admin"
	case "approve", "reject", "answer":
		return role == "admin"
	}
	return false
}

func (c *client) locate(ctx context.Context, e event) (scope, string, error) {
	s, known := c.rooms[e.room]
	if c.service == discord && known {
		return s, "", nil
	}
	if c.service != discord && (!known || e.thread == "") {
		return s, "", nil
	}
	var key, task string
	err := c.db.QueryRowContext(ctx, `SELECT scope,task FROM msg_links
		WHERE service=? AND room=? AND thread=? AND isolated=1`,
		c.service, e.room, e.thread).Scan(&key, &task)
	if errors.Is(err, sql.ErrNoRows) {
		return s, "", nil
	}
	if err != nil {
		return scope{}, "", err
	}
	if scoped, ok := c.scopes[key]; ok {
		return scoped, task, nil
	}
	return scope{}, "", nil
}

// admit commits a normalized command before advancing a Telegram offset or
// acknowledging a Slack envelope. Unauthorized or irrelevant events are drops.
func (c *client) admit(ctx context.Context, e event) error {
	if (!e.sent.IsZero() && time.Since(e.sent) > 24*time.Hour) || e.id == "" || !validID(c.service, e.room, true) || !c.users[e.user] ||
		len(e.text) > 64<<10 || !utf8.ValidString(e.text) || strings.IndexByte(e.text, 0) >= 0 {
		return nil
	}
	s, task, err := c.locate(ctx, e)
	if err != nil {
		return err
	}
	role := s.Users[e.user]
	if !validRole(role) {
		return nil
	}
	p := incoming{
		Request: Request{Key: digest("command", c.service, e.room, e.id), Service: c.service,
			UserID: e.user, Role: role, ProjectID: s.ProjectID, TaskID: task,
			Conversation: digest("conversation", s.key, e.user, e.room, e.thread)},
		destination: destination{Room: e.room, Thread: e.thread},
	}
	if e.button == "" {
		parseCommand(&p.Request, c.clean(e.text), e.room == s.Main || task != "")
		if !permitted(role, p.Action) {
			return nil
		}
		// Never apply a backlogged stop or model change to a later run.
		switch p.Action {
		case "pause", "resume", "retry", "cancel", "model":
			if !e.sent.IsZero() {
				deadline := e.sent.Add(5 * time.Minute)
				if !time.Now().Before(deadline) {
					return nil
				}
				p.ControlExpires = deadline.UnixMilli()
			}
		}
	} else if role != "admin" {
		return nil
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	var count int
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM msg_rx WHERE service=? AND actor=? AND arrived>=?`, c.service, e.user, now.Add(-time.Minute).UnixMilli()).Scan(&count)
	if err != nil {
		return err
	}
	if count >= 30 {
		return nil
	}
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM msg_rx WHERE service=? AND state='pending'", c.service).Scan(&count); err != nil {
		return err
	}
	if count >= 1024 {
		return errors.New("messaging: intake queue full")
	}
	if e.button != "" {
		if err := readChoice(ctx, tx, s.key, e.button, &p); err != nil {
			return err
		}
		if !permitted(role, p.Action) {
			return nil
		}
	}
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO msg_rx (key,service,scope,actor,arrived,body)
		VALUES(?,?,?,?,?,?) ON CONFLICT(key) DO NOTHING`,
		p.Key, c.service, s.key, e.user, now.UnixMilli(), body)
	if err != nil {
		return err
	}
	if rows, err := res.RowsAffected(); err != nil || rows != 1 {
		return err // rolls back any consumed choice on replay
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	signal(c.in)
	return nil
}

// Choice identifiers are opaque, single-use and bound to service, channel,
// project and thread. Untrusted callback values can only select stored options.
func readChoice(ctx context.Context, tx *sql.Tx, key, button string, p *incoming) error {
	id, value, ok := strings.Cut(button, ":")
	idx, err := strconv.Atoi(value)
	if !ok || !idChars.MatchString(id) || err != nil || idx < 0 {
		return nil
	}
	var card choices
	var raw []byte
	err = tx.QueryRowContext(ctx, `SELECT value FROM msg_choices
		WHERE id=? AND scope=? AND room=? AND thread=? AND expires>?`,
		id, key, p.Room, p.Thread, time.Now().UnixMilli()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &card); err != nil {
		return err
	}
	if idx >= len(card.Values) {
		return nil
	}
	switch card.Kind {
	case "approval":
		if idx == 0 {
			p.Action = "approve"
		} else if idx == 1 {
			p.Action = "reject"
		}
	case "reject":
		if idx != 0 || len(card.Values) != 1 {
			return nil
		}
		p.Action = "reject"
	case "question":
		p.Action, p.Text = "answer", card.Values[idx]
	default:
		return nil
	}
	p.ApprovalID, p.TaskID = card.ApprovalID, card.TaskID
	_, err = tx.ExecContext(ctx, `DELETE FROM msg_choices WHERE id=?`, id)
	return err
}

func (c *client) handle(ctx context.Context, s scope, p incoming, arrived int64) (Reply, error) {
	if p.Action == "help" {
		return Reply{Text: c.help()}, nil
	}
	switch p.Action {
	case "pause", "resume", "retry", "cancel", "model":
		// Bound both time in the provider and time in our queue. A command
		// that arrived just before expiry must not get five more minutes.
		if time.Since(time.UnixMilli(arrived)) >= 5*time.Minute ||
			(p.ControlExpires != 0 && time.Now().UnixMilli() >= p.ControlExpires) {
			return Reply{Text: c.local("Command expired. Check the task before retrying.", "명령이 만료됐습니다. 작업 상태를 먼저 확인하세요.")}, nil
		}
	}
	p.Role = s.Users[p.UserID]
	requestCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return c.handler(requestCtx, p.Request)
}
