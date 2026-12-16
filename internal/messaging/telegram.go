package messaging

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

type telegramUser struct {
	ID       int64  `json:"id"`
	Bot      bool   `json:"is_bot"`
	Username string `json:"username"`
}

type telegramMessage struct {
	ID   int64 `json:"message_id"`
	Chat struct {
		ID int64 `json:"id"`
	} `json:"chat"`
	From       telegramUser    `json:"from"`
	Topic      bool            `json:"is_topic_message"`
	Thread     int64           `json:"message_thread_id"`
	Text       string          `json:"text"`
	Date       int64           `json:"date"`
	Forward    json.RawMessage `json:"forward_origin"`
	SenderChat json.RawMessage `json:"sender_chat"`
	Business   string          `json:"business_connection_id"`
}

type telegramUpdate struct {
	ID       *int64           `json:"update_id"`
	Message  *telegramMessage `json:"message"`
	Callback *struct {
		ID      string           `json:"id"`
		Data    string           `json:"data"`
		From    telegramUser     `json:"from"`
		Message *telegramMessage `json:"message"`
	} `json:"callback_query"`
}

func decimal(id int64) string { return strconv.FormatInt(id, 10) }

func (c *client) poll(ctx context.Context) *failure {
	var me telegramUser
	if f := c.call(ctx, "POST", "/getMe", object{}, &me, false); f != nil {
		return f
	}
	if !me.Bot || me.ID <= 0 {
		return fatal("expected a Telegram bot")
	}
	var webhook struct {
		URL string `json:"url"`
	}
	if f := c.call(ctx, "POST", "/getWebhookInfo", object{}, &webhook, false); f != nil {
		return f
	}
	if webhook.URL != "" {
		return fatal("Telegram webhook already configured")
	}
	// Telegram may randomize IDs after long inactivity. Never reuse an offset
	// beyond the retention of updates at the provider.
	id := digest(telegram, decimal(me.ID))
	var offset, changed int64
	err := c.db.QueryRowContext(ctx, "SELECT seq,changed FROM msg_cursor WHERE scope=?", id).Scan(&offset, &changed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return temporary("Telegram offset unavailable")
	}
	c.connection(true, "")
	for ctx.Err() == nil {
		query := object{"timeout": 25, "limit": 100, "allowed_updates": []string{"message", "callback_query"}}
		if time.Since(time.UnixMilli(changed)) < 24*time.Hour {
			query["offset"] = offset
		} else {
			offset = 0
		}
		var batch []telegramUpdate
		if f := c.call(ctx, "POST", "/getUpdates", query, &batch, false); f != nil {
			return f
		}
		for _, u := range batch {
			if u.ID == nil || *u.ID < 0 || *u.ID >= 1<<53 {
				return temporary("invalid Telegram update")
			}
			if *u.ID < offset {
				continue
			}
			if err := c.telegramEvent(ctx, me.Username, u); err != nil {
				return temporary("Telegram admission failed")
			}
			offset, changed = *u.ID+1, time.Now().UnixMilli()
			_, err = c.db.ExecContext(ctx, `INSERT INTO msg_cursor (scope,seq,changed) VALUES(?,?,?)
				ON CONFLICT(scope) DO UPDATE SET seq=excluded.seq, changed=excluded.changed`, id, offset, changed)
			if err != nil {
				return temporary("Telegram offset commit failed")
			}
		}
	}
	return nil
}

func (c *client) telegramEvent(ctx context.Context, username string, update telegramUpdate) error {
	msg := update.Message
	callback := update.Callback
	if callback != nil {
		msg = callback.Message
	}
	if msg == nil || msg.ID <= 0 || msg.Business != "" {
		return nil
	}
	e := event{room: decimal(msg.Chat.ID)}
	if msg.Topic && msg.Thread > 0 {
		e.thread = decimal(msg.Thread)
	}
	if callback != nil {
		if callback.From.Bot || callback.ID == "" || callback.Data == "" {
			return nil
		}
		e.id, e.user, e.button = "callback-"+callback.ID, decimal(callback.From.ID), callback.Data
	} else {
		if msg.From.Bot || msg.Text == "" || len(msg.Forward) > 0 || len(msg.SenderChat) > 0 {
			return nil
		}
		e.id, e.user, e.text, e.sent = decimal(msg.ID), decimal(msg.From.ID), msg.Text, time.Unix(msg.Date, 0)
		// Commands in groups often address a particular bot by username.
		if strings.HasPrefix(e.text, "/") {
			cmd, rest := split(e.text)
			if name, target, ok := strings.Cut(cmd, "@"); ok {
				if !strings.EqualFold(target, username) {
					return nil
				}
				e.text = name + " " + rest
			}
		}
	}
	if err := c.admit(ctx, e); err != nil {
		return err
	}
	if callback != nil {
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if f := c.call(short, "POST", "/answerCallbackQuery", object{"callback_query_id": callback.ID}, nil, true); f != nil {
			c.log("Telegram callback acknowledgement failed")
		}
	}
	return nil
}

func (c *client) telegramPost(ctx context.Context, p post) *failure {
	chatID, err := strconv.ParseInt(p.Room, 10, 64)
	if err != nil {
		return permanent("invalid Telegram chat")
	}
	body := object{"chat_id": chatID}
	if p.Thread != "" {
		thread, err := strconv.ParseInt(p.Thread, 10, 64)
		if err != nil || thread <= 0 {
			return permanent("invalid Telegram topic")
		}
		body["message_thread_id"] = thread
	}
	if len(p.buttons) > 0 {
		var rows [][]object
		for _, button := range p.buttons {
			rows = append(rows, []object{{"text": button.label, "callback_data": button.value}})
		}
		body["reply_markup"] = object{"inline_keyboard": rows}
	}
	method := "/sendMessage"
	var payload any = body
	if len(p.file) > 0 {
		method = "/sendDocument"
		body["caption"] = p.text
		payload = upload{name: p.filename, data: p.file, fields: body}
	} else {
		body["text"] = p.text
		body["link_preview_options"] = object{"is_disabled": true}
	}
	var receipt struct {
		ID int64 `json:"message_id"`
	}
	if f := c.call(ctx, "POST", method, payload, &receipt, true); f != nil {
		return f
	}
	if receipt.ID <= 0 {
		return uncertain("missing Telegram message ID")
	}
	return nil
}

func (c *client) telegramTopic(ctx context.Context, parent, title string) (destination, *failure) {
	chatID, err := strconv.ParseInt(parent, 10, 64)
	if err != nil {
		return destination{}, permanent("invalid Telegram chat")
	}
	var topic struct {
		ID int64 `json:"message_thread_id"`
	}
	if f := c.call(ctx, "POST", "/createForumTopic", object{"chat_id": chatID, "name": title}, &topic, true); f != nil {
		return destination{}, f
	}
	if topic.ID <= 0 {
		return destination{}, uncertain("missing Telegram topic ID")
	}
	return destination{Room: parent, Thread: decimal(topic.ID)}, nil
}
