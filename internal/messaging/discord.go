package messaging

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"runtime"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

// The sequence advances only after admission. A disconnect before that point
// requests a replay from Discord, which is harmless for a committed command.
type discordSession struct {
	id, url    string
	seq        *int64
	identified time.Time
}

func (s *discordSession) reset() {
	*s = discordSession{identified: s.identified}
}

func (s *discordSession) dropped(err error) *failure {
	if websocket.IsCloseError(err, 4004, 4010, 4011, 4012, 4013, 4014) {
		return fatal("Discord rejected the bot, intents or shard configuration")
	}
	if websocket.IsCloseError(err, 4003, 4005, 4007, 4009) {
		s.reset()
	}
	return temporary("Discord Gateway disconnected")
}

type frame struct {
	Op    int             `json:"op"`
	Event string          `json:"t"`
	Seq   *int64          `json:"s"`
	Data  json.RawMessage `json:"d"`
	err   error
}

func (c *client) gateway(ctx context.Context, s *discordSession) *failure {
	address := s.url
	if address == "" {
		var discovery struct {
			URL    string `json:"url"`
			Limits *struct {
				Remaining int     `json:"remaining"`
				Reset     float64 `json:"reset_after"`
			} `json:"session_start_limit"`
		}
		if f := c.call(ctx, "GET", "/gateway/bot", nil, &discovery, false); f != nil {
			return f
		}
		if discovery.Limits != nil && discovery.Limits.Remaining <= 0 {
			return &failure{reason: "Discord session limit reached", after: max(time.Minute, retrySeconds(discovery.Limits.Reset/1000))}
		}
		address = discovery.URL
	}
	if !validServiceURL(address, "wss", "discord.gg") || strings.Contains(address, "?") {
		return fatal("invalid Discord Gateway URL")
	}
	ws, closeSocket, problem := c.connect(ctx, strings.TrimRight(address, "/")+"/?v=10&encoding=json")
	if problem != nil {
		return problem
	}
	defer closeSocket()
	var hello struct {
		Op int `json:"op"`
		D  struct {
			Interval int `json:"heartbeat_interval"`
		} `json:"d"`
	}
	ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := ws.ReadJSON(&hello); err != nil {
		return s.dropped(err)
	}
	if hello.Op != 10 || hello.D.Interval < 100 || hello.D.Interval > 120000 {
		return temporary("invalid Discord hello")
	}
	ws.SetReadDeadline(time.Time{})
	interval := time.Duration(hello.D.Interval) * time.Millisecond
	var start object
	if s.id != "" {
		start = object{"op": 6, "d": object{"token": c.token, "session_id": s.id, "seq": s.seq}}
	} else {
		const intents = 1 | 1<<9 | 1<<12 | 1<<15 // guilds, guild/DM messages, message content
		start = object{"op": 2, "d": object{"token": c.token, "intents": intents,
			"properties": object{"os": runtime.GOOS, "browser": "CatDori", "device": "CatDori"}}}
		s.identified = time.Now()
	}
	if err := writeFrame(ws, start); err != nil {
		return s.dropped(err)
	}
	frames := make(chan frame, 1)
	stop, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		for {
			var next frame
			next.err = ws.ReadJSON(&next)
			select {
			case frames <- next:
			case <-stop:
				return
			}
			if next.err != nil {
				return
			}
		}
	}()
	defer func() { close(stop); ws.Close(); <-finished }()
	ready := time.NewTimer(20 * time.Second)
	defer ready.Stop()
	pulse := time.NewTimer(rand.N(interval))
	defer pulse.Stop()
	awaiting := false
	beat := func() error {
		awaiting = true
		return writeFrame(ws, object{"op": 1, "d": s.seq})
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ready.C:
			return temporary("Discord ready timeout")
		case <-pulse.C:
			if awaiting || beat() != nil {
				return temporary("Discord heartbeat timed out")
			}
			pulse.Reset(interval)
		case f := <-frames:
			if f.err != nil {
				return s.dropped(f.err)
			}
			switch f.Op {
			case 0:
				if f.Seq == nil {
					return temporary("missing Discord sequence")
				}
				switch f.Event {
				case "READY":
					var r struct {
						ID  string `json:"session_id"`
						URL string `json:"resume_gateway_url"`
					}
					if json.Unmarshal(f.Data, &r) != nil || r.ID == "" || !validServiceURL(r.URL, "wss", "discord.gg") {
						return temporary("invalid Discord ready event")
					}
					s.id, s.url = r.ID, r.URL
					fallthrough
				case "RESUMED":
					ready.Stop()
					c.connection(true, "")
				case "MESSAGE_CREATE", "INTERACTION_CREATE":
					if err := c.discordEvent(ctx, f.Event, f.Data); err != nil {
						return temporary("Discord admission failed")
					}
				}
				s.seq = f.Seq
			case 1:
				if err := beat(); err != nil {
					return s.dropped(err)
				}
			case 7:
				return temporary("Discord requested reconnect")
			case 9:
				if string(f.Data) != "true" {
					s.reset()
				}
				return temporary("Discord session expired")
			case 11:
				awaiting = false
			}
		}
	}
}

type discordUser struct {
	ID  string `json:"id"`
	Bot bool   `json:"bot"`
}

func (c *client) discordEvent(ctx context.Context, kind string, raw []byte) error {
	var d struct {
		ID        string            `json:"id"`
		Channel   string            `json:"channel_id"`
		Type      int               `json:"type"`
		Content   string            `json:"content"`
		Webhook   string            `json:"webhook_id"`
		Author    discordUser       `json:"author"`
		Stamp     time.Time         `json:"timestamp"`
		Snapshots []json.RawMessage `json:"message_snapshots"`
		Token     string            `json:"token"`
		Member    struct {
			User discordUser `json:"user"`
		} `json:"member"`
		User discordUser `json:"user"`
		Data struct {
			CustomID string `json:"custom_id"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &d) != nil || !numeric.MatchString(d.ID) {
		return nil
	}
	if kind == "MESSAGE_CREATE" {
		if (d.Type != 0 && d.Type != 19) || d.Author.Bot || d.Webhook != "" || len(d.Snapshots) > 0 {
			return nil
		}
		return c.admit(ctx, event{id: d.ID, user: d.Author.ID, room: d.Channel, text: d.Content, sent: d.Stamp})
	}
	if d.Type != 3 || d.Data.CustomID == "" || !tokenChars.MatchString(d.Token) {
		return nil
	}
	user := d.Member.User
	if user.ID == "" {
		user = d.User
	}
	if user.Bot {
		return nil
	}
	short, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	if err := c.admit(short, event{id: d.ID, user: user.ID, room: d.Channel, button: d.Data.CustomID}); err != nil {
		return err
	}
	// The interaction token is used only for this immediate acknowledgement.
	if f := c.call(short, "POST", "/interactions/"+d.ID+"/"+d.Token+"/callback", object{"type": 6}, nil, true); f != nil {
		c.log("Discord button acknowledgement failed")
	}
	return nil
}

func discordMessage(text string) object {
	return object{
		"content": text, "flags": 4,
		"allowed_mentions": object{"parse": []string{}, "replied_user": false},
	}
}

func (c *client) discordPost(ctx context.Context, p post) *failure {
	body := discordMessage(p.text)
	body["nonce"], body["enforce_nonce"] = p.nonce, true
	if len(p.buttons) > 0 {
		var rows []object
		var row []object
		for i, button := range p.buttons {
			row = append(row, object{"type": 2, "style": 1, "label": button.label, "custom_id": button.value})
			if len(row) == 5 || i == len(p.buttons)-1 {
				rows = append(rows, object{"type": 1, "components": row})
				row = nil
			}
		}
		body["components"] = rows
	}
	var payload any = body
	if len(p.file) > 0 {
		body["attachments"] = []object{{"id": 0, "filename": p.filename}}
		payload = upload{name: p.filename, data: p.file, fields: body}
	}
	var receipt struct {
		ID string `json:"id"`
	}
	if f := c.call(ctx, "POST", "/channels/"+p.Room+"/messages", payload, &receipt, true); f != nil {
		return f
	}
	if !numeric.MatchString(receipt.ID) {
		return uncertain("missing Discord message ID")
	}
	return nil
}

func (c *client) discordThread(ctx context.Context, s scope, title string) (destination, *failure) {
	base := "/channels/" + s.Work
	var channel struct {
		Type  int `json:"type"`
		Flags int `json:"flags"`
	}
	if f := c.call(ctx, "GET", base, nil, &channel, false); f != nil {
		return destination{}, f
	}
	body := object{"name": title, "auto_archive_duration": 1440}
	switch channel.Type {
	case 0:
		body["type"] = 11
	case 5:
		body["type"] = 10
	case 15, 16:
		if channel.Flags&16 != 0 && len(s.ForumTags) == 0 {
			return destination{}, permanent("set forum_tags for this Discord forum")
		}
		body["message"] = discordMessage(title)
		if len(s.ForumTags) > 0 {
			body["applied_tags"] = s.ForumTags
		}
	default:
		return destination{}, permanent("unsupported Discord work channel")
	}
	var thread struct {
		ID     string `json:"id"`
		Parent string `json:"parent_id"`
	}
	if f := c.call(ctx, "POST", base+"/threads", body, &thread, true); f != nil {
		return destination{}, f
	}
	if !numeric.MatchString(thread.ID) || thread.Parent != s.Work {
		return destination{}, uncertain("unexpected Discord thread receipt")
	}
	return destination{Room: thread.ID}, nil
}
