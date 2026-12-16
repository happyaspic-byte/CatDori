package hub

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/instance"
	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/routing"
	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// Ports are assigned to production implementations by New. Tests use local
// simulators with the same durable request and cursor semantics.
type transport struct {
	probe   func(context.Context, worker.Target) (worker.HostInfo, error)
	inspect func(context.Context, worker.Target, string) (omp.Capabilities, error)
	start   func(context.Context, worker.Target, worker.Job) (worker.Snapshot, error)
	poll    func(context.Context, worker.Target, string, int64) (worker.Snapshot, error)
	control func(context.Context, worker.Target, string, omp.Control) error
	ack     func(context.Context, worker.Target, string, int64) error
}

type Hub struct {
	frozen      bool
	db          *sql.DB
	home        string
	config      instance.Config
	started     time.Time
	clock       func() time.Time
	bridge      *messaging.Bridge
	transport   transport
	github      gitops.GitHub
	eventsMu    sync.Mutex
	events      chan struct{}
	busy        sync.Map
	wg          sync.WaitGroup
	kick        chan struct{}
	inspections chan struct{}
	deferredAt  time.Time // owned by the single duty loop
}

func New(ctx context.Context, home string, cfg instance.Config) (*Hub, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	db, err := OpenDB(ctx, home)
	if err != nil {
		return nil, err
	}
	h := &Hub{db: db, home: home, config: cfg, started: time.Now(), clock: time.Now, events: make(chan struct{}), kick: make(chan struct{}, 1),
		inspections: make(chan struct{}, min(4, runtime.GOMAXPROCS(0))),
		github:      gitops.GitHub{Token: cfg.GitHubToken},
		transport:   transport{worker.Probe, worker.Inspect, worker.Start, worker.Poll, worker.Control, worker.Ack},
	}
	if cfg.Messaging.Discord != nil || cfg.Messaging.Telegram != nil || cfg.Messaging.Slack != nil {
		h.bridge, err = messaging.New(db, cfg.Messaging, h.handleMessenger, func(msg string) { h.report("messenger", errors.New(msg)) })
		if err != nil {
			db.Close()
			return nil, err
		}
	}
	err = h.run(ctx, func(q *transaction) error {
		_, h.frozen = get[map[string]bool](q, "restore", "review")
		if _, ok := get[Settings](q, "settings", "global"); !ok {
			q.put("settings", "global", "", Settings{MaxAgents: 4, Roles: map[string]routing.Role{}, ApprovalMode: "write", TimeoutSec: 21600, Integrations: []string{}})
		}
		if _, ok := get[node](q, "worker", "local"); !ok {
			q.put("worker", "local", "", node{Worker: Worker{ID: "local", Name: "local", Status: "unknown", Weight: 1, Slots: 2, Tools: []string{}, Projects: []string{}}})
		}
		// Never admit against observations captured before this process started.
		for _, w := range all[node](q, "worker") {
			w.UpdatedAt = ""
			w.Inspected = time.Time{}
			if w.Status != "draining" {
				w.Status = "unknown"
			}
			q.put("worker", w.ID, "", w)
		}
		q.log("info", "hub.start", "", "CatDori "+instance.Version)
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return h, nil
}
func (h *Hub) Close() error { return h.db.Close() }
func (h *Hub) signal() {
	h.eventsMu.Lock()
	defer h.eventsMu.Unlock()
	close(h.events)
	h.events = make(chan struct{})
}
func (h *Hub) changes() <-chan struct{} {
	h.eventsMu.Lock()
	defer h.eventsMu.Unlock()
	return h.events
}
func (h *Hub) wake() {
	select {
	case h.kick <- struct{}{}:
	default:
	}
}
func (h *Hub) report(event string, err error) {
	if err == nil || errors.Is(err, context.Canceled) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if e := h.run(ctx, func(q *transaction) error { q.log("error", event, "", err.Error()); return nil }); e != nil {
		log.Printf("CatDori: %s (could not record event)", event)
	}
}
func (h *Hub) launch(ctx context.Context, key string, timeout time.Duration, fn func(context.Context) error) {
	if _, busy := h.busy.LoadOrStore(key, true); busy {
		return
	}
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		defer h.busy.Delete(key)
		job, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		if err := fn(job); err != nil && ctx.Err() == nil {
			h.report(key, err)
		}
	}()
}
