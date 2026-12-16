package messaging

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var slackTimestamp = regexp.MustCompile(`^[0-9]{1,12}\.[0-9]{1,10}$`)
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
var slackUnescape = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&")

type slackIdentity struct {
	Team string `json:"team_id"`
	User string `json:"user_id"`
}

type envelope struct {
	Type string          `json:"type"`
	ID   string          `json:"envelope_id"`
	Data json.RawMessage `json:"payload"`
}

func (c *client) socketMode(ctx context.Context) *failure {
	var me slackIdentity
	if f := c.call(ctx, "POST", "/auth.test", url.Values{}, &me, false); f != nil {
		return f
	}
	if !slackID.MatchString(me.Team) || !slackID.MatchString(me.User) {
		return fatal("invalid Slack account")
	}
	var socket struct {
		URL string `json:"url"`
	}
	if f := c.call(ctx, "POST", "/apps.connections.open", url.Values{}, &socket, false); f != nil {
		return f
	}
	if !validServiceURL(socket.URL, "wss", "slack.com") {
		return fatal("invalid Slack socket URL")
	}
	ws, closeSocket, f := c.connect(ctx, socket.URL)
	if f != nil {
		return f
	}
	defer closeSocket()
	ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	var hello envelope
	if err := ws.ReadJSON(&hello); err != nil || hello.Type != "hello" {
		return temporary("Slack hello failed")
	}
	c.connection(true, "")
	pong := ws.PingHandler()
	ws.SetPingHandler(func(data string) error {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		return pong(data)
	})
	for ctx.Err() == nil {
		ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		var e envelope
		if err := ws.ReadJSON(&e); err != nil || e.Type == "disconnect" {
			return temporary("Slack socket disconnected")
		}
		if e.ID == "" {
			continue
		}
		short, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := c.slackEvent(short, me, e)
		cancel()
		if err != nil {
			return temporary("Slack admission failed")
		}
		if err = writeFrame(ws, object{"envelope_id": e.ID}); err != nil {
			return temporary("Slack acknowledgement failed")
		}
	}
	return nil
}

func (c *client) slackEvent(ctx context.Context, me slackIdentity, e envelope) error {
	var p struct {
		Team  string `json:"team_id"`
		Event struct {
			Type    string `json:"type"`
			Subtype string `json:"subtype"`
			Bot     string `json:"bot_id"`
			User    string `json:"user"`
			Room    string `json:"channel"`
			Text    string `json:"text"`
			TS      string `json:"ts"`
			Thread  string `json:"thread_ts"`
		} `json:"event"`
		TeamInfo struct {
			ID string `json:"id"`
		} `json:"team"`
		User struct {
			ID string `json:"id"`
		} `json:"user"`
		Channel struct {
			ID string `json:"id"`
		} `json:"channel"`
		Message struct {
			Thread string `json:"thread_ts"`
		} `json:"message"`
		Actions []struct {
			Value string `json:"value"`
		} `json:"actions"`
	}
	var ev event
	switch e.Type {
	case "events_api":
		if json.Unmarshal(e.Data, &p) != nil || p.Team != me.Team {
			return nil
		}
		m := p.Event
		if (m.Type != "message" && m.Type != "app_mention") || m.Subtype != "" || m.Bot != "" || m.User == me.User || !slackTimestamp.MatchString(m.TS) {
			return nil
		}
		text := slackUnescape.Replace(strings.TrimSpace(strings.TrimPrefix(m.Text, "<@"+me.User+">")))
		seconds, _, _ := strings.Cut(m.TS, ".")
		at, _ := strconv.ParseInt(seconds, 10, 64)
		ev = event{id: m.TS, user: m.User, room: m.Room, thread: m.Thread, text: text, sent: time.Unix(at, 0)}
	case "interactive":
		if json.Unmarshal(e.Data, &p) != nil || p.TeamInfo.ID != me.Team || len(p.Actions) != 1 {
			return nil
		}
		ev = event{id: e.ID, user: p.User.ID, room: p.Channel.ID, thread: p.Message.Thread, button: p.Actions[0].Value}
	case "slash_commands":
		var cmd struct {
			Name string `json:"command"`
			Text string `json:"text"`
			Room string `json:"channel_id"`
			User string `json:"user_id"`
			Team string `json:"team_id"`
		}
		if json.Unmarshal(e.Data, &cmd) != nil || cmd.Team != me.Team || cmd.Name != "/catdori" {
			return nil
		}
		ev = event{id: e.ID, user: cmd.User, room: cmd.Room, text: "!catdori " + cmd.Text}
	default:
		return nil
	}
	if ev.thread != "" && !slackTimestamp.MatchString(ev.thread) {
		return nil
	}
	return c.admit(ctx, ev)
}

func (c *client) slackMessage(ctx context.Context, p post) (string, *failure) {
	text := slackEscape.Replace(p.text)
	body := object{
		"channel": p.Room, "text": text, "mrkdwn": false, "parse": "none",
		"unfurl_links": false, "unfurl_media": false,
	}
	if p.Thread != "" {
		body["thread_ts"] = p.Thread
	}
	if len(p.buttons) > 0 {
		if len([]rune(text)) > 3000 {
			return "", permanent("Slack decision text exceeds limit")
		}
		var buttons []object
		for _, b := range p.buttons {
			buttons = append(buttons, object{"type": "button", "text": object{"type": "plain_text", "text": slackEscape.Replace(b.label)}, "value": b.value, "action_id": b.value})
		}
		body["blocks"] = []object{
			{"type": "section", "expand": true, "text": object{"type": "plain_text", "text": text}},
			{"type": "actions", "elements": buttons},
		}
	}
	var receipt struct {
		TS      string `json:"ts"`
		Channel string `json:"channel"`
	}
	if f := c.call(ctx, "POST", "/chat.postMessage", body, &receipt, true); f != nil {
		return "", f
	}
	if !slackTimestamp.MatchString(receipt.TS) || receipt.Channel != p.Room {
		return "", uncertain("invalid Slack message receipt")
	}
	return receipt.TS, nil
}

func (c *client) slackThread(ctx context.Context, parent, title string) (destination, *failure) {
	ts, f := c.slackMessage(ctx, post{destination: destination{Room: parent}, text: title})
	return destination{Room: parent, Thread: ts}, f
}

func (c *client) slackPost(ctx context.Context, p post) *failure {
	if len(p.file) == 0 {
		_, f := c.slackMessage(ctx, p)
		return f
	}
	var ticket struct {
		URL string `json:"upload_url"`
		ID  string `json:"file_id"`
	}
	form := url.Values{"filename": {p.filename}, "length": {strconv.Itoa(len(p.file))}}
	if f := c.call(ctx, "POST", "/files.getUploadURLExternal", form, &ticket, false); f != nil {
		return f
	}
	if !validServiceURL(ticket.URL, "https", "files.slack.com") || !strings.HasPrefix(ticket.URL, "https://files.slack.com/upload/") || !slackID.MatchString(ticket.ID) {
		return permanent("invalid Slack upload ticket")
	}
	// This short-lived URL authorizes only the upload. Do not send either
	// bearer token to the file store. Uncompleted uploads are discarded.
	if _, f := c.exchange(ctx, "POST", ticket.URL, "", "application/octet-stream", p.file, false); f != nil {
		return f
	}
	body := object{
		"files": []object{{"id": ticket.ID, "title": p.filename}}, "channel_id": p.Room,
		"initial_comment": slackEscape.Replace(p.text),
	}
	if p.Thread != "" {
		body["thread_ts"] = p.Thread
	}
	return c.call(ctx, "POST", "/files.completeUploadExternal", body, nil, true)
}
