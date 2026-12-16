package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
)

var errCanceled = errors.New("worker canceled by hub")

func (l *ledger) control(ctx context.Context, id string, c omp.Control) error {
	switch c.Kind {
	case "cancel":
		// A lost start may be delayed in transit. A cancellation received
		// first reserves a tombstone, so even that delayed start cannot
		// run. A completed receipt wins over a late cancellation.
		ts := now()
		_, err := l.db.ExecContext(ctx, `INSERT INTO attempts
			(id,digest,task,session,state,stage,heartbeat,progress,cancel)
			VALUES(?,'','','','canceled','queued',?,?,1)
			ON CONFLICT(id) DO UPDATE SET cancel=1,
			state=CASE WHEN state='queued' THEN 'canceled' ELSE state END,
			payload=CASE WHEN state='queued' THEN NULL ELSE payload END
			`, id, ts, ts)
		return err
	case "answer":
		if c.ID == "" {
			return errors.New("answer requires dialog ID")
		}
	case "steer", "model", "state", "compact":
	default:
		return errors.New("unsupported worker control")
	}
	body, err := json.Marshal(c)
	if err != nil || len(body) > 64<<10 {
		return errors.New("invalid or oversized worker control")
	}
	key := c.Kind + ":" + c.ID
	if c.ID == "" {
		key += token()
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var prev string
	err = tx.QueryRowContext(ctx, "SELECT digest FROM inbox WHERE attempt=? AND key=?", id, key).Scan(&prev)
	if err == nil {
		if prev == digest(body) {
			return nil
		}
		return ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO inbox(attempt,key,digest,body)
		SELECT id,?,?,? FROM attempts WHERE id=? AND state='running' AND cancel=0
		AND (SELECT count(*) FROM inbox WHERE attempt=? AND body IS NOT NULL)<256`,
		key, digest(body), body, id, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("worker inbox is closed or full")
	}
	return tx.Commit()
}

// monitor runs inside the detached process. It never blocks a cancellation
// behind a slow OMP inbox and does not generate any idle model traffic.
func (l *ledger) monitor(ctx context.Context, id string, inbox chan<- omp.Control) error {
	poll := time.NewTicker(250 * time.Millisecond)
	defer poll.Stop()
	hb := time.NewTicker(3 * time.Second)
	defer hb.Stop()
	for {
		if err := l.deliver(ctx, id, inbox); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-poll.C:
		case <-hb.C:
			if _, err := l.db.ExecContext(ctx, `UPDATE attempts SET heartbeat=? WHERE id=? AND state='running'`, now(), id); err != nil {
				return err
			}
		}
	}
}

func (l *ledger) deliver(ctx context.Context, id string, inbox chan<- omp.Control) error {
	var cancel bool
	if err := l.db.QueryRowContext(ctx, "SELECT cancel FROM attempts WHERE id=? AND state='running'", id).Scan(&cancel); err != nil {
		return err
	}
	if cancel {
		return errCanceled
	}
	var seq int64
	var data []byte
	err := l.db.QueryRowContext(ctx, `SELECT seq,body FROM inbox WHERE attempt=?
		AND body IS NOT NULL ORDER BY seq LIMIT 1`, id).Scan(&seq, &data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var c omp.Control
	if err := json.Unmarshal(data, &c); err != nil {
		return err
	}
	select {
	case inbox <- c:
		_, err := l.db.ExecContext(ctx, "UPDATE inbox SET body=NULL WHERE seq=?", seq)
		if err == nil && c.Kind == "answer" {
			l.activity.Lock()
			defer l.activity.Unlock()
			ts := now()
			_, err = l.db.ExecContext(ctx, `UPDATE attempts SET stage=?,progress=?,heartbeat=?
				WHERE id=? AND stage='approval'`, l.observe("dialog_closed", c.ID), ts, ts, id)
		}
		return err
	default:
		return nil
	}
}
