package messaging

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type choices struct {
	TaskID, ApprovalID, Kind string
	Values                   []string
}

type button struct {
	label, value string
}

type post struct {
	destination
	nonce, text, filename string
	buttons               []button
	file                  []byte
}

func filename(name string) string {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || strings.ContainsRune("._-", r) {
			return r
		}
		return '_'
	}, name)
	name = strings.TrimLeft(name, ".")
	if name == "" || len(name) > 128 {
		return "result.bin"
	}
	return name
}

func (b *Bridge) fileData(data []byte) []byte {
	text := string(data)
	if utf8.ValidString(text) && !strings.Contains(text, "\x00") {
		return []byte(b.clean(text))
	}
	if b.mask.Replace(text) != text {
		return nil
	}
	return data
}

// Provider limits differ on how to count non-BMP characters. UTF-16 units
// are a conservative bound for all three. Never split a UTF-8 code point.
func prefix(text string, units int) string {
	for i, r := range text {
		units--
		if r > 0xffff {
			units--
		}
		if units < 0 {
			return text[:i]
		}
	}
	return text
}

func (c *client) target(ctx context.Context, s scope, m outgoing) (destination, error) {
	if m.Room != "" {
		return m.destination, nil
	}
	if m.TaskID != "" {
		// If the notice was emitted from inside the handler, give its origin
		// binding the opportunity to commit before looking it up.
		c.dispatch.Lock()
		defer c.dispatch.Unlock()
		var key string
		var dst destination
		err := c.db.QueryRowContext(ctx,
			"SELECT scope,room,thread FROM msg_links WHERE project=? AND task=?",
			s.ProjectID, m.TaskID).Scan(&key, &dst.Room, &dst.Thread)
		if err == nil {
			// A task created in a chat stays in that chat, even when the
			// same project is configured on another service.
			if key != s.key {
				return destination{}, nil
			}
			return dst, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return destination{}, err
		}
	}
	// The hub can survive a crash between task creation and acknowledging
	// the original sender. Never broadcast a chat task lacking a binding.
	if m.ChatOrigin {
		return destination{}, nil
	}
	room := s.Main
	if s.Ops != "" {
		room = s.Ops
	}
	if m.Kind == "alert" || m.Kind == "approval" || m.Kind == "question" {
		room = s.Main
		if s.Alerts != "" {
			room = s.Alerts
		}
	}
	return destination{Room: room}, nil
}

func (c *client) card(ctx context.Context, s scope, key string, m outgoing, p *post) error {
	values := m.Options
	kind := "question"
	if len(values) == 0 {
		if m.Kind == "question" {
			p.text += "\n!answer " + m.ApprovalID + " " + c.local("<answer>", "<답변>")
			return nil
		}
		kind = "approval"
		values = []string{c.local("Approve", "승인"), c.local("Reject", "거절")}
	}
	id := digest("choice", s.key, key)[:32]
	for idx, v := range values {
		if prefix(v, 70) != v || strings.ContainsAny(v, "\r\n") {
			p.text += "\n" + c.local("See all options in the dashboard.", "대시보드에서 선택지를 확인하세요.")
			p.buttons = nil
			return nil
		}
		p.buttons = append(p.buttons, button{label: v, value: id + ":" + strconv.Itoa(idx)})
	}
	data, err := json.Marshal(choices{TaskID: m.TaskID, ApprovalID: m.ApprovalID, Kind: kind, Values: values})
	if err != nil {
		return err
	}
	_, err = c.db.ExecContext(ctx, `INSERT INTO msg_choices (id,scope,room,thread,expires,value)
		VALUES (?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`,
		id, s.key, p.Room, p.Thread, time.Now().Add(24*time.Hour).UnixMilli(), data)
	return err
}

func (c *client) deliver(ctx context.Context, s scope, key string, m outgoing, file []byte) *failure {
	if m.Open {
		return c.open(ctx, s, m.TaskID, m.Text)
	}
	dst, err := c.target(ctx, s, m)
	if err != nil {
		return temporary("destination lookup failed")
	}
	if dst.Room == "" {
		return nil
	}
	p := post{destination: dst, nonce: prefix(key, 24), text: strings.TrimSpace(m.Text), filename: m.FileName, file: file}
	if m.Kind != "reply" && m.TaskID != "" {
		p.text = "[" + m.TaskID + "] " + p.text
	}
	if m.Kind == "approval" || m.Kind == "question" {
		p.text = c.local("Decision requested", "확인 요청") + " · " + p.text
		if prefix(p.text, 1900) == p.text {
			if err := c.card(ctx, s, key, m, &p); err != nil {
				return temporary("button record failed")
			}
		}
	}
	limit := 1900
	if len(file) > 0 {
		limit = 980
	}
	if shortened := prefix(p.text, limit); shortened != p.text {
		// Never ask an operator to approve a truncated command. Send the
		// complete record as a file and redirect decisions to the dashboard.
		if len(file) == 0 {
			p.file = []byte(p.text)
			p.filename = "catdori.txt"
		}
		p.text = prefix(shortened, 800) + "…\n" + c.local("Full details in CatDori.", "전체 내용은 CatDori에서 확인하세요.")
		p.buttons = nil
	}
	switch c.service {
	case discord:
		return c.discordPost(ctx, p)
	case telegram:
		return c.telegramPost(ctx, p)
	default:
		return c.slackPost(ctx, p)
	}
}

func (c *client) open(ctx context.Context, s scope, task, title string) *failure {
	parent := s.Work
	if parent == "" {
		parent = s.Main
	}
	if title == "" {
		title = "CatDori"
	}
	title = prefix(title, 62) + " · " + prefix(s.ProjectID, 8) + "/" + prefix(task, 8)
	var dst destination
	var problem *failure
	switch c.service {
	case discord:
		dst, problem = c.discordThread(ctx, s, title)
	case telegram:
		dst, problem = c.telegramTopic(ctx, parent, title)
	case slack:
		dst, problem = c.slackThread(ctx, parent, title)
	}
	if problem != nil {
		return problem
	}
	// Only record acknowledged destinations. If journaling the remote
	// result fails, keep the original reply route and never create a second
	// thread on a blind retry.
	r, err := c.db.ExecContext(ctx, `UPDATE msg_links SET room=?,thread=?,isolated=1
		WHERE scope=? AND task=? AND isolated=0`, dst.Room, dst.Thread, s.key, task)
	if err != nil {
		return uncertain("thread created but binding unavailable")
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return uncertain("thread created but binding changed")
	}
	return nil
}
