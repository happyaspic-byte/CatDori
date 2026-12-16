package messaging

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

const (
	discord  = "discord"
	telegram = "telegram"
	slack    = "slack"
)

var (
	numeric    = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	tgRoom     = regexp.MustCompile(`^-?[1-9][0-9]{0,15}$`)
	slackID    = regexp.MustCompile(`^[A-Z][A-Z0-9]{2,31}$`)
	tokenChars = regexp.MustCompile(`^[A-Za-z0-9_.:-]{8,512}$`)
	idChars    = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.:-]{0,127}$`)
)

func (cfg Config) bots() map[string]*Bot {
	return map[string]*Bot{discord: cfg.Discord, telegram: cfg.Telegram, slack: cfg.Slack}
}

func validID(service, id string, room bool) bool {
	if service == slack {
		return slackID.MatchString(id)
	}
	if room && service == telegram {
		return tgRoom.MatchString(id)
	}
	return numeric.MatchString(id)
}

func validRole(role string) bool {
	return role == "admin" || role == "operator" || role == "viewer"
}

// Validate rejects ambiguous routing before opening a connection or a queue.
func (cfg Config) Validate() error {
	if cfg.Language != "" && cfg.Language != "en" && cfg.Language != "ko" {
		return errors.New("messaging: language must be en or ko")
	}
	for service, bot := range cfg.bots() {
		if bot == nil {
			continue
		}
		if !tokenChars.MatchString(bot.Token) || (service == slack && !tokenChars.MatchString(bot.AppToken)) {
			return fmt.Errorf("%s: invalid or missing credentials", service)
		}
		if len(bot.Routes) == 0 {
			return fmt.Errorf("%s: configure at least one route", service)
		}
		projects := make(map[string]bool)
		rooms := make(map[string]string)
		for _, r := range bot.Routes {
			if !idChars.MatchString(r.ProjectID) || projects[r.ProjectID] || r.Main == "" || len(r.Users) == 0 {
				return fmt.Errorf("%s: each route needs a distinct project_id, main and users", service)
			}
			projects[r.ProjectID] = true
			if len(r.ForumTags) > 0 {
				if service != discord || len(r.ForumTags) > 5 || r.Work == "" {
					return errors.New("messaging: forum_tags requires a Discord work channel and at most five tags")
				}
				for _, tag := range r.ForumTags {
					if !numeric.MatchString(tag) {
						return errors.New("messaging: invalid forum tag ID")
					}
				}
			}
			if r.Topics && service != telegram {
				return fmt.Errorf("%s: topics is a Telegram option", service)
			}
			for _, room := range []string{r.Main, r.Work, r.Ops, r.Alerts} {
				if room == "" {
					continue
				}
				if !validID(service, room, true) || (rooms[room] != "" && rooms[room] != r.ProjectID) {
					return fmt.Errorf("%s: channel IDs must be valid and unique across projects", service)
				}
				rooms[room] = r.ProjectID
			}
			for user, role := range r.Users {
				if !validID(service, user, false) || !validRole(role) {
					return fmt.Errorf("%s: invalid user ID or role", service)
				}
			}
		}
	}
	return nil
}

// Bridge uses the hub's existing database. Only a single hub runs a given
// bridge at a time. The lock coordinates replies with out-of-band task updates.
type Bridge struct {
	db       *sql.DB
	handler  Handler
	log      func(string)
	bots     []*client
	mask     *strings.Replacer
	ko       bool
	dispatch sync.RWMutex
}

type scope struct {
	Route
	key string
}

type client struct {
	dialer *websocket.Dialer
	*Bridge
	service, token, appToken string
	scopes                   map[string]scope
	rooms                    map[string]scope
	users                    map[string]bool
	api                      string
	http                     *http.Client
	in, out                  chan struct{}
	mu                       sync.Mutex
	status                   Status
}

// Status excludes tokens, network addresses, provider bodies and user content.
type Status struct {
	Service           string `json:"service"`
	Connected         bool   `json:"connected"`
	LastError         string `json:"last_error,omitempty"`
	LastDeliveryError string `json:"last_delivery_error,omitempty"`
}

func (b *Bridge) Status() []Status {
	result := make([]Status, 0, len(b.bots))
	for _, c := range b.bots {
		c.mu.Lock()
		result = append(result, c.status)
		c.mu.Unlock()
	}
	return result
}

func (c *client) connection(ok bool, reason string) {
	c.mu.Lock()
	changed := c.status.Connected != ok || c.status.LastError != reason
	c.status.Connected, c.status.LastError = ok, reason
	c.mu.Unlock()
	if changed && !ok && reason != "" {
		c.log(c.service + " disconnected: " + reason)
	}
}

func (c *client) deliveryError(reason string) {
	c.mu.Lock()
	c.status.LastDeliveryError = reason
	c.mu.Unlock()
	if reason != "" {
		c.log(c.service + " delivery: " + reason)
	}
}

func digest(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

func (b *Bridge) clean(text string) string {
	return redact.Text(b.mask.Replace(text))
}

func (b *Bridge) local(en, ko string) string {
	if b.ko {
		return ko
	}
	return en
}

// New initializes the durable inbox and outbox. It makes no network requests.
func New(db *sql.DB, cfg Config, handler Handler, log func(string)) (*Bridge, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if db == nil || handler == nil {
		return nil, errors.New("messaging: database and handler are required")
	}
	if log == nil {
		log = func(string) {}
	}
	b := &Bridge{db: db, handler: handler, log: log, ko: cfg.Language == "ko"}
	var secrets []string
	bots := cfg.bots()
	for _, service := range []string{discord, telegram, slack} {
		bot := bots[service]
		if bot == nil {
			continue
		}
		for _, value := range []string{bot.Token, bot.AppToken} {
			if value != "" {
				secrets = append(secrets, value, "[redacted]")
			}
		}
		c := &client{
			dialer: &websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: 10 * time.Second},
			Bridge: b, service: service, token: bot.Token, appToken: bot.AppToken,
			scopes: map[string]scope{}, rooms: map[string]scope{}, users: map[string]bool{},
			in: make(chan struct{}, 1), out: make(chan struct{}, 1),
			status: Status{Service: service},
			http: &http.Client{
				Timeout:       40 * time.Second,
				CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			},
		}
		switch service {
		case discord:
			c.api = "https://discord.com/api/v10"
		case telegram:
			c.api = "https://api.telegram.org/bot" + c.token
		case slack:
			c.api = "https://slack.com/api"
		}
		for _, r := range bot.Routes {
			// A changed destination or token must never inherit the old
			// queue. A role change is checked again before handling.
			key := digest(service, c.token, c.appToken, r.ProjectID, r.Main, r.Work, r.Ops, r.Alerts, fmt.Sprint(r.Topics))
			r.Users = cloneUsers(r.Users)
			r.ForumTags = append([]string(nil), r.ForumTags...)
			s := scope{Route: r, key: key}
			c.scopes[key] = s
			for _, room := range []string{r.Main, r.Work, r.Ops, r.Alerts} {
				if room != "" {
					c.rooms[room] = s
				}
			}
			for user := range r.Users {
				c.users[user] = true
			}
		}
		b.bots = append(b.bots, c)
	}
	b.mask = strings.NewReplacer(secrets...)
	if len(b.bots) != 0 {
		if err := b.initialize(); err != nil {
			return nil, err
		}
	}
	return b, nil
}

func cloneUsers(users map[string]string) map[string]string {
	c := make(map[string]string, len(users))
	for id, role := range users {
		c[id] = role
	}
	return c
}

// Run isolates the network readers, command handlers and delivery loops of
// each service. Cancel the context and wait for Run before closing the DB.
func (b *Bridge) Run(ctx context.Context) {
	var group sync.WaitGroup
	for _, c := range b.bots {
		group.Go(func() { c.listen(ctx) })
		group.Go(func() { c.drain(ctx, true) })
		group.Go(func() { c.drain(ctx, false) })
	}
	if len(b.bots) > 0 {
		group.Go(func() {
			ticker := time.NewTicker(time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := b.prune(ctx); err != nil && ctx.Err() == nil {
						b.log("messaging retention failed")
					}
				}
			}
		})
	}
	group.Wait()
}

func signal(wake chan struct{}) {
	select {
	case wake <- struct{}{}:
	default:
	}
}

func wait(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// BoundNotice captures authorized destinations in the hub's transaction.
// The keys are private, contain no plaintext credentials and are never
// inferred from a message or filled in after a restart.
type BoundNotice struct {
	Notice
	Routes []string
}

func (b *Bridge) Bind(n Notice) BoundNotice {
	out := BoundNotice{Notice: n}
	for _, c := range b.bots {
		for key, s := range c.scopes {
			if s.ProjectID == n.ProjectID {
				out.Routes = append(out.Routes, key)
			}
		}
	}
	return out
}

// Notify journals one project-scoped notification without waiting on a bot.
// Reusing a key for a project and kind is idempotent during retention.
func (b *Bridge) Notify(ctx context.Context, n Notice) error {
	return b.Deliver(ctx, b.Bind(n))
}

// Deliver intersects the original and current routes. A legacy unbound
// outbox entry cannot be forwarded to a newly configured room.
func (b *Bridge) Deliver(ctx context.Context, pending BoundNotice) error {
	n := pending.Notice
	if len(b.bots) == 0 || len(pending.Routes) == 0 {
		return nil
	}
	switch n.Kind {
	case "progress", "result", "alert", "ops":
	case "approval", "question":
		if !idChars.MatchString(n.ApprovalID) {
			return errors.New("messaging: missing approval ID")
		}
	default:
		return errors.New("messaging: invalid notification kind")
	}
	if n.ProjectID == "" || (n.TaskID != "" && !idChars.MatchString(n.TaskID)) {
		return errors.New("messaging: project and valid task ID required")
	}
	if n.Key == "" {
		n.Key = digest(n.TaskID, n.ApprovalID, n.Text)
	}
	if n.Kind == "approval" || n.Kind == "question" {
		// Discard incomplete content before encoding. A large prompt or
		// choice set must not block the outbox with an oversized payload.
		if !visibleDialog(n) || b.clean(n.Text) != n.Text {
			n.Incomplete, n.Text, n.Options = true, "", nil
		} else {
			for _, option := range n.Options {
				if b.clean(option) != option {
					n.Incomplete, n.Text, n.Options = true, "", nil
					break
				}
			}
		}
	} else {
		n.Text = b.clean(n.Text)
		n.Options = nil
	}
	key := n.Key
	n.Key = ""
	p := outgoing{Notice: n}
	body, err := json.Marshal(p)
	if err != nil || len(body) > maxPayload {
		return errors.New("messaging: notification exceeds limit")
	}
	for _, c := range b.bots {
		for _, s := range c.scopes {
			if s.ProjectID != n.ProjectID || !slices.Contains(pending.Routes, s.key) {
				continue
			}
			if err := c.enqueue(ctx, b.db, s.key, digest("event", s.key, n.Kind, key), body, nil); err != nil {
				return err
			}
			signal(c.out)
		}
	}
	return nil
}
