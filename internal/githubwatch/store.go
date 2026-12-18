// Package githubwatch monitors registered GitHub repositories for CatDori.
// Open pull requests and issues are recorded as durable watch items in the
// hub's existing records table and converted into ordinary CatDori tasks.
// Observe mode only reads GitHub; act mode may publish comments and fix pull
// requests through the existing task pipeline. Merges always require the
// project's AutoMerge policy and the existing merge gate.
package githubwatch

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
)

const (
	WatchKind = "watch"
	ItemKind  = "watch_item"

	ModeObserve = "observe"
	ModeAct     = "act"

	KindPR    = "pr"
	KindIssue = "issue"

	DefaultIntervalSec = 300
	MinIntervalSec     = 30
	MaxIntervalSec     = 86400
)

// Watch is a registered repository monitor. Interval is in seconds and
// LastSeen records the last poll attempt so outages cannot cause a hot loop.
type Watch struct {
	ID        string   `json:"id"`
	Repo      string   `json:"repo"`
	ProjectID string   `json:"project_id"`
	Mode      string   `json:"mode"`
	Enabled   bool     `json:"enabled"`
	Interval  int      `json:"interval"`
	Labels    []string `json:"labels,omitempty"`
	LastSeen  string   `json:"last_seen"`
	LastError string   `json:"last_error,omitempty"`
	CreatedAt string   `json:"created_at"`
}

// Item is one observed pull request or issue revision. Its ID is the durable
// deduplication key: repo#number@head_sha for pull requests and
// repo#number@updated_at for issues.
type Item struct {
	ID               string `json:"id"`
	WatchID          string `json:"watch_id"`
	ProjectID        string `json:"project_id"`
	Repo             string `json:"repo"`
	Number           int    `json:"number"`
	Kind             string `json:"kind"`
	Title            string `json:"title"`
	URL              string `json:"url"`
	HeadSHA          string `json:"head_sha,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
	State            string `json:"state"`
	Mode             string `json:"mode"`
	TaskID           string `json:"task_id,omitempty"`
	TaskKind         string `json:"task_kind,omitempty"`
	Decision         string `json:"decision,omitempty"`
	Outcome          string `json:"outcome"`
	HandledAt        string `json:"handled_at"`
	CommentState     string `json:"comment_state,omitempty"`
	CommentID        int64  `json:"comment_id,omitempty"`
	CommentError     string `json:"comment_error,omitempty"`
	CommentAttemptAt string `json:"comment_attempt_at,omitempty"`
}

// DB is satisfied by both *sql.DB and *sql.Tx. The hub runs its own
// transactions and passes q.Tx so item insertion and task creation commit
// together.
type DB interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// Normalize fills defaults and canonicalizes labels. It does not reject bad values.
func Normalize(w *Watch) {
	w.Repo = strings.TrimSpace(w.Repo)
	w.Mode = strings.ToLower(strings.TrimSpace(w.Mode))
	if w.Mode == "" {
		w.Mode = ModeObserve
	}
	if w.Interval == 0 {
		w.Interval = DefaultIntervalSec
	}
	seen := map[string]bool{}
	labels := make([]string, 0, len(w.Labels))
	for _, label := range w.Labels {
		label = strings.TrimSpace(label)
		key := strings.ToLower(label)
		if label == "" || seen[key] {
			continue
		}
		seen[key] = true
		labels = append(labels, label)
	}
	if len(labels) == 0 {
		w.Labels = nil
	} else {
		w.Labels = labels
	}
}

// Validate checks a normalized watch before it is stored.
func Validate(w Watch) error {
	if !gitops.ValidRepo(w.Repo) {
		return errors.New("expected GitHub owner/repository")
	}
	if strings.TrimSpace(w.ProjectID) == "" {
		return errors.New("watch requires a project")
	}
	if w.Mode != ModeObserve && w.Mode != ModeAct {
		return errors.New("watch mode must be observe or act")
	}
	if w.Interval < MinIntervalSec || w.Interval > MaxIntervalSec {
		return fmt.Errorf("watch interval must be %d–%d seconds", MinIntervalSec, MaxIntervalSec)
	}
	if len(w.Labels) > 20 {
		return errors.New("at most 20 watch labels")
	}
	for _, label := range w.Labels {
		if strings.TrimSpace(label) == "" || len(label) > 50 || strings.ContainsAny(label, "\r\n\x00") {
			return errors.New("invalid watch label")
		}
	}
	return nil
}

// Due reports whether an enabled watch is due at now.
func Due(w Watch, now time.Time) bool {
	if !w.Enabled {
		return false
	}
	if w.LastSeen == "" {
		return true
	}
	last, err := time.Parse(time.RFC3339Nano, w.LastSeen)
	if err != nil {
		return true
	}
	interval := w.Interval
	if interval <= 0 {
		interval = DefaultIntervalSec
	}
	return !now.Before(last.Add(time.Duration(interval) * time.Second))
}

func scanRecords[T any](rows *sql.Rows, err error) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		var data []byte
		var v T
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func putRecord(ctx context.Context, db DB, kind, id, parent string, v any) error {
	if id == "" {
		return errors.New("empty record ID")
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = db.ExecContext(ctx, "INSERT INTO records(kind,id,parent,data) VALUES(?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET parent=excluded.parent,data=excluded.data", kind, id, parent, string(data))
	return err
}

// ListWatches returns all registered watches in creation order.
func ListWatches(ctx context.Context, db DB) ([]Watch, error) {
	rows, err := db.QueryContext(ctx, "SELECT data FROM records WHERE kind=? ORDER BY rowid", WatchKind)
	return scanRecords[Watch](rows, err)
}

// GetWatch returns one watch by ID.
func GetWatch(ctx context.Context, db DB, id string) (Watch, bool, error) {
	var data []byte
	err := db.QueryRowContext(ctx, "SELECT data FROM records WHERE kind=? AND id=?", WatchKind, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Watch{}, false, nil
	}
	if err != nil {
		return Watch{}, false, err
	}
	var w Watch
	if err := json.Unmarshal(data, &w); err != nil {
		return Watch{}, false, err
	}
	return w, true, nil
}

// PutWatch creates or replaces a watch record.
func PutWatch(ctx context.Context, db DB, w Watch) error {
	return putRecord(ctx, db, WatchKind, w.ID, w.ProjectID, w)
}

// DeleteWatch removes a watch registration. Recorded watch items remain as
// durable history until explicitly removed with the rest of the hub state.
func DeleteWatch(ctx context.Context, db DB, id string) error {
	_, err := db.ExecContext(ctx, "DELETE FROM records WHERE kind=? AND id=?", WatchKind, id)
	return err
}

// ListItems returns recorded items for one watch (or all watches when watchID
// is empty), newest first.
func ListItems(ctx context.Context, db DB, watchID string) ([]Item, error) {
	if watchID == "" {
		rows, err := db.QueryContext(ctx, "SELECT data FROM records WHERE kind=? ORDER BY rowid DESC LIMIT 200", ItemKind)
		return scanRecords[Item](rows, err)
	}
	rows, err := db.QueryContext(ctx, "SELECT data FROM records WHERE kind=? AND parent=? ORDER BY rowid DESC LIMIT 200", ItemKind, watchID)
	return scanRecords[Item](rows, err)
}

// GetItem returns one recorded item by its deduplication key.
func GetItem(ctx context.Context, db DB, id string) (Item, bool, error) {
	var data []byte
	err := db.QueryRowContext(ctx, "SELECT data FROM records WHERE kind=? AND id=?", ItemKind, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Item{}, false, nil
	}
	if err != nil {
		return Item{}, false, err
	}
	var it Item
	if err := json.Unmarshal(data, &it); err != nil {
		return Item{}, false, err
	}
	return it, true, nil
}

// PutItem creates or replaces an item record.
func PutItem(ctx context.Context, db DB, it Item) error {
	return putRecord(ctx, db, ItemKind, it.ID, it.WatchID, it)
}

// HasItem reports whether the deduplication key was already recorded. Use it
// inside the same transaction that records the item and creates its task.
func HasItem(ctx context.Context, db DB, id string) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, "SELECT 1 FROM records WHERE kind=? AND id=?", ItemKind, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
