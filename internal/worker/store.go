package worker

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/redact"
	_ "modernc.org/sqlite"
)

// The worker ledger is independent of the hub's SQLite database and survives
// its restarts/restores. A row is reserved BEFORE exec. Only a queued row may
// transition to running; reconciling a lost runner never relaunches that row.
const schema = `
CREATE TABLE IF NOT EXISTS identity (
 singleton INTEGER PRIMARY KEY CHECK (singleton=1),
 token TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS attempts (
 id TEXT PRIMARY KEY,
 digest TEXT NOT NULL,
 task TEXT NOT NULL,
 session TEXT NOT NULL,
 payload BLOB,
 state TEXT NOT NULL,
 stage TEXT NOT NULL,
 heartbeat INTEGER NOT NULL,
 progress INTEGER NOT NULL,
 launched INTEGER NOT NULL DEFAULT 0,
 launches INTEGER NOT NULL DEFAULT 0,
 cancel INTEGER NOT NULL DEFAULT 0,
 seq INTEGER NOT NULL DEFAULT 0,
 bytes INTEGER NOT NULL DEFAULT 0,
 result BLOB,
 ack INTEGER,
 pruned INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX IF NOT EXISTS active_task ON attempts(task) WHERE state IN ('queued','running');
CREATE UNIQUE INDEX IF NOT EXISTS active_session ON attempts(session) WHERE state IN ('queued','running');
CREATE INDEX IF NOT EXISTS harvest ON attempts(ack) WHERE pruned=0;
CREATE INDEX IF NOT EXISTS active ON attempts(state) WHERE state IN ('queued','running');
CREATE TABLE IF NOT EXISTS events (
 attempt TEXT NOT NULL REFERENCES attempts(id),
 seq INTEGER NOT NULL,
 at INTEGER NOT NULL,
 event BLOB NOT NULL,
 PRIMARY KEY(attempt,seq)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS inbox (
 seq INTEGER PRIMARY KEY,
 attempt TEXT NOT NULL REFERENCES attempts(id),
 key TEXT NOT NULL,
 digest TEXT NOT NULL,
 body BLOB,
 UNIQUE(attempt,key)
);
CREATE INDEX IF NOT EXISTS pending ON inbox(attempt,seq) WHERE body IS NOT NULL;
PRAGMA user_version=1;
`

type ledger struct {
	// The detached executor owns one active turn on this handle. Update its
	// tool/dialog sets and durable stage together with approval delivery.
	activity       sync.Mutex
	tools, dialogs map[string]bool
	db             *sql.DB
	dir            string
	identity       string
}

func token() string {
	var data [16]byte
	rand.Read(data[:])
	return hex.EncodeToString(data[:])
}

func openLedger(ctx context.Context, dir string) (*ledger, error) {
	name := filepath.Join(dir, "worker.sqlite")
	st, err := os.Lstat(name)
	if os.IsNotExist(err) {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		switch {
		case err == nil:
			if err := f.Close(); err != nil {
				return nil, err
			}
		case !os.IsExist(err):
			return nil, err
		}
		st, err = os.Lstat(name)
		if err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || runtime.GOOS != "windows" && !private(st) {
		return nil, errors.New("worker ledger must be a private owner-only regular file")
	}
	path := filepath.ToSlash(name)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path}
	params := url.Values{"_txlock": {"immediate"}, "_pragma": {"busy_timeout(5000)", "foreign_keys(1)", "synchronous(FULL)"}}
	u.RawQuery = params.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	l := &ledger{db: db, dir: dir}
	if err := l.init(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return l, nil
}

func (l *ledger) init(ctx context.Context) error {
	var version int
	if err := l.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		// Simultaneous journal mode upgrades can fail immediately with
		// SQLITE_BUSY, bypassing busy_timeout. Serialize only first use,
		// including across SSH processes. A crashed owner releases the lock.
		lock := flock.New(filepath.Join(l.dir, "initialize.lock"), flock.SetPermissions(0600))
		wait, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := lock.TryLockContext(wait, 5*time.Millisecond); err != nil {
			return fmt.Errorf("waiting for worker ledger initialization: %w", err)
		}
		defer lock.Unlock()
		// Another connection may already have committed the entire schema.
		if err := l.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
	}
	if version == 0 {
		var mode string
		if err := l.db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode); err != nil {
			return err
		}
		if mode != "wal" {
			return errors.New("worker ledger requires SQLite WAL on local storage")
		}
		tx, err := l.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.ExecContext(ctx, schema); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO identity VALUES (1,?)", token()); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
	} else if version != 1 {
		return fmt.Errorf("unsupported worker ledger schema %d", version)
	}
	return l.db.QueryRowContext(ctx, "SELECT token FROM identity WHERE singleton=1").Scan(&l.identity)
}

func now() int64 { return time.Now().UnixNano() }

func (l *ledger) existing(ctx context.Context, id, hash string) error {
	var previous string
	if err := l.db.QueryRowContext(ctx, "SELECT digest FROM attempts WHERE id=?", id).Scan(&previous); err != nil {
		return err
	}
	// A cancellation that arrived before Start has no request digest.
	if previous != "" && previous != hash {
		return ErrConflict
	}
	return nil
}

func (l *ledger) reject(ctx context.Context, id, hash string, reason error) error {
	rejected := fmt.Errorf("%w: %v", ErrRejected, reason)
	if !safeID.MatchString(id) {
		return rejected
	}
	message := redact.Text(rejected.Error())
	if len(message) > 2048 {
		message = ErrRejected.Error()
	}
	data, err := json.Marshal(Snapshot{State: Failed, Error: message})
	if err != nil {
		return err
	}
	// A retransmission may arrive before the original Start. Return a
	// permanent refusal only after it is impossible for either to launch.
	ts := now()
	res, err := l.db.ExecContext(ctx, `INSERT INTO attempts
		(id,digest,task,session,state,stage,heartbeat,progress,result)
		VALUES(?,?,'','','failed','admission',?,?,?) ON CONFLICT(id) DO NOTHING`, id, hash, ts, ts, data)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		// Another Start or cancellation won while we inspected the project.
		return l.existing(ctx, id, hash)
	}
	return rejected
}

func (l *ledger) reserve(ctx context.Context, t Target, j Job) error {
	wire, err := json.Marshal(j)
	if err != nil {
		return err
	}
	d := digest(append(append(wire, 0), t.Root...))
	// A retry after the checkout moved, or after a software upgrade, must
	// retrieve the same receipt, not dispatch a modified command.
	if err := l.existing(ctx, j.ID, d); !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	a, err := admit(t, j)
	if err != nil {
		return l.reject(ctx, j.ID, d, err)
	}
	data, err := json.Marshal(a)
	if err != nil {
		return err
	}
	ts := now()
	res, err := l.db.ExecContext(ctx, `INSERT OR IGNORE INTO attempts
		(id,digest,task,session,payload,state,stage,heartbeat,progress)
		VALUES(?,?,?,?,?,'queued','queued',?,?)`, j.ID, d, j.TaskID, a.sessionKey(), data, ts, ts)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 1 {
		return err
	}
	if err := l.existing(ctx, j.ID, d); !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return ErrBusy
}

func (l *ledger) status(ctx context.Context, id string, after int64) (Snapshot, error) {
	var s Snapshot
	var result []byte
	var hb, progress, seq int64
	var state, stage string
	var pruned bool
	err := l.db.QueryRowContext(ctx, `SELECT state,stage,heartbeat,progress,seq,result,pruned
		FROM attempts WHERE id=?`, id).Scan(&state, &stage, &hb, &progress, &seq, &result, &pruned)
	if errors.Is(err, sql.ErrNoRows) {
		return s, ErrNotFound
	}
	if err != nil {
		return s, err
	}
	if pruned {
		return s, ErrPruned
	}
	if after < 0 || after > seq {
		return s, errors.New("worker event cursor out of range")
	}
	if result != nil {
		if err := json.Unmarshal(result, &s); err != nil {
			return s, err
		}
	}
	s.ID, s.Identity, s.State, s.Stage = id, l.identity, state, stage
	s.Heartbeat, s.Progress = time.Unix(0, hb).UTC(), time.Unix(0, progress).UTC()
	s.Cursor = after
	if after == seq {
		return s, nil
	}
	// Capture a high-water mark. Events and seq are committed together.
	rows, err := l.db.QueryContext(ctx, `SELECT seq,at,event FROM events WHERE attempt=?
		AND seq>? AND seq<=? ORDER BY seq LIMIT 128`, id, after, seq)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	bytes := 0
	for rows.Next() {
		var e Event
		var when int64
		var data []byte
		if err := rows.Scan(&e.Seq, &when, &data); err != nil {
			return s, err
		}
		if e.Seq != s.Cursor+1 {
			return s, errors.New("worker event gap")
		}
		if err := json.Unmarshal(data, &e.Event); err != nil {
			return s, err
		}
		e.Time = time.Unix(0, when).UTC()
		s.Events = append(s.Events, e)
		s.Cursor = e.Seq
		bytes += len(data)
		if bytes >= 512<<10 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return s, err
	}
	if s.Cursor == after {
		return s, errors.New("worker events unavailable")
	}
	s.More = s.Cursor < seq
	return s, nil
}

func (l *ledger) ack(ctx context.Context, id string, seq int64) error {
	res, err := l.db.ExecContext(ctx, `UPDATE attempts SET ack=coalesce(ack,?)
		WHERE id=? AND seq=? AND state NOT IN ('queued','running')`, now(), id, seq)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("no completed worker receipt at this sequence")
	}
	return nil
}

func (l *ledger) prune(ctx context.Context) error {
	// Bounded roll-forward. Keep the ID, digest and state tombstone forever.
	cutoff := time.Now().Add(-7 * 24 * time.Hour).UnixNano()
	var id string
	err := l.db.QueryRowContext(ctx, `SELECT id FROM attempts WHERE pruned=0
		AND ack<? ORDER BY ack LIMIT 1`, cutoff).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		"DELETE FROM events WHERE attempt=?",
		"DELETE FROM inbox WHERE attempt=?",
		"UPDATE attempts SET pruned=1, result=NULL WHERE id=?",
	} {
		if _, err := tx.ExecContext(ctx, stmt, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := os.Remove(l.lease(id).Path()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// A short tool or subagent can finish while a long build is still active.
// Only the final matching end event returns that turn to the idle watchdog.
func (l *ledger) observe(kind, id string) string {
	switch kind {
	case "approval", "question":
		if l.dialogs == nil {
			l.dialogs = map[string]bool{}
		}
		l.dialogs[id] = true
	case "dialog_closed":
		delete(l.dialogs, id)
	case "tool_start", "tool_update":
		if l.tools == nil {
			l.tools = map[string]bool{}
		}
		l.tools[id] = true
	case "tool_end":
		delete(l.tools, id)
	case "ready", "assistant":
	default:
		return ""
	}
	if len(l.dialogs) > 0 {
		return "approval"
	}
	if len(l.tools) > 0 {
		return "tool"
	}
	return "omp"
}

// appendEvent writes one OMP event and progress marker atomically. Telemetry
// alone cannot keep a stuck job "fresh". No tool argument or raw RPC log is stored.
func (l *ledger) appendEvent(ctx context.Context, id string, e omp.Event) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return errors.New("worker event exceeds 2 MiB")
	}
	l.activity.Lock()
	defer l.activity.Unlock()
	stage := l.observe(e.Kind, e.ID)
	progress := e.Kind != "state" && e.Kind != "notice"
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := writeEvent(ctx, tx, id, data, stage, progress); err != nil {
		return err
	}
	return tx.Commit()
}

var errEventLimit = errors.New("worker attempt ended or log limit exceeded")

func writeEvent(ctx context.Context, tx *sql.Tx, id string, data []byte, stage string, progress bool) error {
	ts := now()
	res, err := tx.ExecContext(ctx, `UPDATE attempts SET
		heartbeat=?, progress=CASE WHEN ? THEN ? ELSE progress END,
		stage=coalesce(nullif(?,''),stage), seq=seq+1, bytes=bytes+?
		WHERE id=? AND state='running' AND bytes+?<=?`, ts, progress, ts, stage, len(data), id, len(data), 128<<20)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errEventLimit
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO events(attempt,seq,at,event)
		SELECT id,seq,?,? FROM attempts WHERE id=?`, ts, data, id)
	return err
}

func (l *ledger) finish(ctx context.Context, id, previous string, s Snapshot) error {
	if !s.Terminal() {
		return errors.New("invalid terminal worker state")
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if previous == Running {
		if err := finishInbox(ctx, tx, id, &s); err != nil {
			return err
		}
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		s.State, s.Error, s.Result.Text = Failed, "worker result exceeds 8 MiB", ""
		data, err = json.Marshal(s)
		if err != nil || len(data) > 8<<20 {
			return errors.New("cannot store worker receipt")
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE attempts SET state=?,heartbeat=?,result=?,payload=NULL
		WHERE id=? AND state=?`, s.State, now(), data, id, previous); err != nil {
		return err
	}
	return tx.Commit()
}
