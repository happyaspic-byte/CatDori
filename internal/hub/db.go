package hub

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/happyaspic-byte/CatDori/internal/messaging"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	_ "modernc.org/sqlite"
)

const Database = "hub.db"
const Schema = 1

// Each aggregate is a typed document. A parent key indexes bounded lookups.
// The partial indexes below enforce uniqueness even across concurrent clients.
const schemaSQL = `
CREATE TABLE records (
 kind TEXT NOT NULL,
 id TEXT NOT NULL,
 parent TEXT NOT NULL,
 data TEXT NOT NULL CHECK(json_valid(data)),
 PRIMARY KEY(kind,id)
);
CREATE INDEX children ON records(kind,parent);
CREATE INDEX task_status ON records(json_extract(data,'$.status')) WHERE kind='task';
CREATE INDEX usage_date ON records(json_extract(data,'$.created_at')) WHERE kind='usage';
CREATE UNIQUE INDEX one_attempt ON records(json_extract(data,'$.AgentID')) WHERE kind='active';
CREATE UNIQUE INDEX one_project ON records(json_extract(data,'$.name') COLLATE NOCASE) WHERE kind='project';
CREATE UNIQUE INDEX one_worker ON records(json_extract(data,'$.name') COLLATE NOCASE) WHERE kind='worker';
CREATE UNIQUE INDEX one_host ON records(json_extract(data,'$.Identity')) WHERE kind='worker' AND json_extract(data,'$.Identity')<>'';
PRAGMA user_version=1;
`

func OpenDB(ctx context.Context, dir string) (*sql.DB, error) {
	path := filepath.ToSlash(filepath.Join(dir, Database))
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String()+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(FULL)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	err = initialize(ctx, db)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
func initialize(ctx context.Context, db *sql.DB) error {
	var wal string
	if err := db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&wal); err != nil {
		return err
	}
	if wal != "wal" {
		return errors.New("SQLite WAL unavailable")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	switch v {
	case 0:
		if _, err = tx.Exec(schemaSQL); err != nil {
			return err
		}
	case Schema:
	default:
		return fmt.Errorf("unsupported database schema %d (want %d)", v, Schema)
	}
	return tx.Commit()
}

func id() string { return uuid.NewString() }

const layout = "2006-01-02T15:04:05.000000000Z"

func stamp(t time.Time) string { return t.UTC().Format(layout) }
func parse(s string) time.Time { t, _ := time.Parse(time.RFC3339Nano, s); return t }

type transaction struct {
	*sql.Tx
	now     time.Time
	err     error
	changed bool
	bridge  *messaging.Bridge
}

// run serializes short local state changes. Network, processes, and even other
// DB users (bot spool) must be invoked outside this function.
func (h *Hub) run(ctx context.Context, fn func(*transaction) error) error {
	tx, err := h.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := &transaction{Tx: tx, now: h.clock().UTC(), bridge: h.bridge}
	err = fn(q)
	if q.err != nil {
		return q.err
	}
	if err != nil {
		return err
	}
	if err = tx.Commit(); err == nil && q.changed {
		h.signal()
	}
	return err
}
func (q *transaction) fail(err error) {
	if q.err == nil {
		q.err = err
	}
}
func (q *transaction) exec(sql string, args ...any) {
	if q.err != nil {
		return
	}
	_, err := q.Exec(sql, args...)
	q.fail(err)
}
func (q *transaction) put(kind, key, parent string, v any) {
	if q.err != nil {
		return
	}
	if key == "" {
		q.fail(errors.New("empty record ID"))
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		q.fail(err)
		return
	}
	q.exec("INSERT INTO records(kind,id,parent,data) VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET parent=excluded.parent,data=excluded.data", kind, key, parent, string(b))
	switch kind {
	case "task", "project", "worker", "dialog", "session", "message", "settings", "schedule", "log", "pull", "usage", "agent", "watch", "watch_item":
		q.changed = true
	}
}
func (q *transaction) remove(kind, key string) {
	q.exec("DELETE FROM records WHERE kind=? AND id=?", kind, key)
	if kind == "worker" || kind == "schedule" {
		q.changed = true
	}
}
func get[T any](q *transaction, kind, key string) (v T, ok bool) {
	if q.err != nil {
		return
	}
	var b []byte
	err := q.QueryRow("SELECT data FROM records WHERE kind=? AND id=?", kind, key).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	q.fail(err)
	return v, err == nil
}
func must[T any](q *transaction, kind, key string) T {
	v, ok := get[T](q, kind, key)
	if !ok {
		q.fail(missing(kind))
	}
	return v
}

// where is an internal SQL fragment. All caller values are bound arguments.
func list[T any](q *transaction, kind, where string, args ...any) []T {
	out := []T{}
	if q.err != nil {
		return out
	}
	rows, err := q.Query("SELECT data FROM records WHERE kind=? "+where, append([]any{kind}, args...)...)
	if err != nil {
		q.fail(err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var v T
		if err = rows.Scan(&b); err == nil {
			err = json.Unmarshal(b, &v)
		}
		if err != nil {
			q.fail(err)
			return out
		}
		out = append(out, v)
	}
	q.fail(rows.Err())
	return out
}
func children[T any](q *transaction, kind, parent string) []T {
	return list[T](q, kind, "AND parent=? ORDER BY rowid", parent)
}
func all[T any](q *transaction, kind string) []T { return list[T](q, kind, "ORDER BY rowid") }
func (q *transaction) log(level, event, task, msg string) {
	l := Log{id(), level, event, short(redact.Text(msg), 2048), task, stamp(q.now)}
	q.put("log", l.ID, task, l)
}
func (q *transaction) message(session, kind, text string) {
	if text == "" {
		return
	}
	m := Message{id(), session, kind, short(redact.Text(text), 65536), stamp(q.now)}
	q.put("message", m.ID, session, m)
}
func (q *transaction) notify(t Task, kind, text string, d *dialog) {
	if q.bridge == nil {
		return
	}
	n := messaging.Notice{Key: id(), ChatOrigin: strings.HasPrefix(t.Source, "messenger:"), TaskID: t.ID, ProjectID: t.ProjectID, Kind: kind, Text: short(redact.Text(text), 10000)}
	if d != nil {
		n.ApprovalID = d.ID
		n.Incomplete = n.Text != d.Question
		n.Options = d.Options
	}
	if pending := q.bridge.Bind(n); len(pending.Routes) > 0 {
		q.put("notice", n.Key, t.ProjectID, pending)
	}
}
func short(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return strings.ToValidUTF8(s[:limit], "") + "…"
}

type problem struct {
	code int
	text string
}

func (p *problem) Error() string   { return p.text }
func invalid(reason string) error  { return &problem{400, reason} }
func missing(kind string) error    { return &problem{404, kind + " not found"} }
func conflict(reason string) error { return &problem{409, reason} }
