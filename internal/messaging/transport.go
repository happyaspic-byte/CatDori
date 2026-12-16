package messaging

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"mime/multipart"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

const maxResponse = 4 << 20

type object = map[string]any

// Failures contain controlled descriptions only. net/http errors can include
// a bot token or a signed callback URL. Never propagate them or an API body.
type failure struct {
	reason  string
	retry   bool
	unknown bool
	fatal   bool
	after   time.Duration
}

func (f *failure) Error() string       { return f.reason }
func temporary(reason string) *failure { return &failure{reason: reason, retry: true} }
func uncertain(reason string) *failure { return &failure{reason: reason, unknown: true} }
func permanent(reason string) *failure { return &failure{reason: reason} }
func fatal(reason string) *failure     { return &failure{reason: reason, fatal: true} }

func backoff(attempt int) time.Duration {
	return min(1<<min(attempt, 6)*time.Second, time.Minute) + time.Duration(rand.IntN(1000))*time.Millisecond
}

func (c *client) listen(ctx context.Context) {
	var session discordSession
	defer func() {
		if ctx.Err() != nil {
			c.connection(false, "")
		}
	}()
	for attempt := 0; ctx.Err() == nil; attempt++ {
		started := time.Now()
		var f *failure
		switch c.service {
		case discord:
			f = c.gateway(ctx, &session)
		case telegram:
			f = c.poll(ctx)
		case slack:
			f = c.socketMode(ctx)
		}
		if ctx.Err() != nil {
			return
		}
		if f == nil {
			f = temporary("connection closed")
		}
		c.connection(false, f.reason)
		if f.fatal {
			return
		}
		if time.Since(started) > time.Minute {
			attempt = 0
		}
		delay := max(backoff(attempt), f.after)
		if c.service == discord && session.id == "" {
			delay = max(delay, time.Until(session.identified.Add(6*time.Second)))
		}
		if !wait(ctx, delay) {
			return
		}
	}
}

// Allow only provider-issued secure sockets. Tokens never follow a URL read
// from a chat, a project, an environment variable or a redirect.
func validServiceURL(raw, scheme, host string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != scheme || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == host || (scheme == "wss" && strings.HasSuffix(h, "."+host))
}

func (c *client) connect(ctx context.Context, raw string) (*websocket.Conn, func(), *failure) {
	conn, response, err := c.dialer.DialContext(ctx, raw, nil)
	if err != nil {
		if response != nil {
			response.Body.Close()
		}
		return nil, nil, temporary("WebSocket connection failed")
	}
	conn.SetReadLimit(maxResponse)
	closeOnCancel := context.AfterFunc(ctx, func() { conn.Close() })
	return conn, func() {
		closeOnCancel()
		conn.Close()
	}, nil
}

func writeFrame(ws *websocket.Conn, msg any) error {
	if err := ws.SetWriteDeadline(time.Now().Add(3 * time.Second)); err != nil {
		return err
	}
	return ws.WriteJSON(msg)
}

type upload struct {
	name   string
	data   []byte
	fields object
}

// A form upload is bounded by maxFile before reaching the transport.
func encode(service string, payload any) ([]byte, string, error) {
	switch v := payload.(type) {
	case nil:
		return nil, "", nil
	case url.Values:
		return []byte(v.Encode()), "application/x-www-form-urlencoded", nil
	case upload:
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		name := "document"
		fields := v.fields
		if service == discord {
			name = "files[0]"
			fields = object{"payload_json": v.fields}
		}
		for k, x := range fields {
			text, ok := x.(string)
			if !ok {
				raw, err := json.Marshal(x)
				if err != nil {
					return nil, "", err
				}
				text = string(raw)
			}
			if err := w.WriteField(k, text); err != nil {
				return nil, "", err
			}
		}
		part, err := w.CreateFormFile(name, v.name)
		if err != nil {
			return nil, "", err
		}
		if _, err = part.Write(v.data); err != nil {
			return nil, "", err
		}
		if err = w.Close(); err != nil {
			return nil, "", err
		}
		return buf.Bytes(), w.FormDataContentType(), nil
	default:
		b, err := json.Marshal(payload)
		return b, "application/json", err
	}
}

func retrySeconds(seconds float64) time.Duration {
	if seconds <= 0 || math.IsNaN(seconds) {
		return 0
	}
	// Never turn a large provider delay into an immediate retry. Receipts
	// themselves expire after seven days.
	return time.Duration(math.Ceil(min(seconds, 7*86400)*1000)) * time.Millisecond
}

// Do not retry a write after losing its response. A 429 is a provider's
// explicit refusal, so it is safe to reschedule after the advertised delay.
func (c *client) exchange(ctx context.Context, method, target, auth, contentType string, body []byte, write bool) ([]byte, *failure) {
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(body))
	if err != nil {
		return nil, permanent("invalid request")
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if c.service == discord {
		req.Header.Set("User-Agent", "DiscordBot (https://github.com/happyaspic-byte/CatDori, 1)")
	} else {
		req.Header.Set("User-Agent", "CatDori/1 (+https://github.com/happyaspic-byte/CatDori)")
	}
	var started atomic.Bool
	trace := &httptrace.ClientTrace{WroteHeaders: func() { started.Store(true) }}
	req = req.WithContext(httptrace.WithClientTrace(ctx, trace))
	resp, err := c.http.Do(req)
	if err != nil {
		if write && started.Load() {
			return nil, uncertain("delivery unconfirmed")
		}
		return nil, temporary("transport unavailable")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		if write {
			return nil, uncertain("unreadable delivery receipt")
		}
		return nil, temporary("unreadable response")
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		header := resp.Header.Get("Retry-After")
		wait, err := strconv.ParseFloat(header, 64)
		if err != nil || math.IsNaN(wait) {
			wait = 0
			if at, err := http.ParseTime(header); err == nil {
				wait = time.Until(at).Seconds()
			}
		}
		var detail struct {
			Delay      float64 `json:"retry_after"`
			Parameters struct {
				Delay float64 `json:"retry_after"`
			} `json:"parameters"`
		}
		_ = json.Unmarshal(raw, &detail)
		f := temporary("rate limited")
		f.after = retrySeconds(max(1, wait, detail.Delay, detail.Parameters.Delay))
		return nil, f
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, fatal("credentials rejected")
	}
	if resp.StatusCode == http.StatusConflict && c.service == telegram {
		return nil, &failure{reason: "another Telegram consumer is active", retry: true, after: 30 * time.Second}
	}
	if resp.StatusCode >= 500 || resp.StatusCode == http.StatusRequestTimeout {
		if write {
			return nil, uncertain("server did not confirm delivery")
		}
		return nil, temporary("server unavailable")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, permanent(fmt.Sprintf("request refused (HTTP %d)", resp.StatusCode))
	}
	return raw, nil
}

func (c *client) call(ctx context.Context, method, path string, payload, result any, write bool) *failure {
	body, contentType, err := encode(c.service, payload)
	if err != nil {
		return permanent("cannot encode request")
	}
	auth := ""
	switch c.service {
	case discord:
		if !strings.HasPrefix(path, "/interactions/") {
			auth = "Bot " + c.token
		}
	case slack:
		auth = "Bearer " + c.token
		if path == "/apps.connections.open" {
			auth = "Bearer " + c.appToken
		}
	}
	raw, f := c.exchange(ctx, method, c.api+path, auth, contentType, body, write)
	if f != nil {
		return f
	}
	if c.service != discord {
		var envelope struct {
			OK     bool            `json:"ok"`
			Result json.RawMessage `json:"result"`
			Error  string          `json:"error"`
		}
		if err = json.Unmarshal(raw, &envelope); err != nil {
			if write {
				return uncertain("malformed delivery receipt")
			}
			return temporary("malformed API response")
		}
		if !envelope.OK {
			switch envelope.Error {
			case "invalid_auth", "token_revoked", "account_inactive", "not_authed", "missing_scope":
				return fatal("credential or scope rejected")
			case "ratelimited", "rate_limited":
				return &failure{reason: "rate limited", retry: true, after: time.Minute}
			case "internal_error", "fatal_error", "request_timeout":
				if write {
					return uncertain("provider could not confirm delivery")
				}
				return temporary("provider unavailable")
			}
			return permanent("provider rejected request")
		}
		if c.service == telegram {
			raw = envelope.Result
		}
	}
	if result != nil {
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			err = errors.New("empty response")
		} else {
			err = json.Unmarshal(raw, result)
		}
		if err != nil {
			if write {
				return uncertain("invalid delivery receipt")
			}
			return temporary("invalid API response")
		}
	}
	return nil
}
