package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
)

var errCanceled = errors.New("worker canceled by hub")
var errControlConflict = fmt.Errorf("%w: %w", ErrRejected, ErrConflict)

// ValidateControl checks the actual encoded payload, including the dialog
// or message ID and JSON escaping. Call it after assigning the ID and before
// persisting a hub command. The worker repeats this check on receipt.
func ValidateControl(c omp.Control) error {
	_, err := encodeControl(c)
	return err
}

func encodeControl(c omp.Control) ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRejected, err)
	}
	body, err := json.Marshal(c)
	if err != nil || len(body) > 64<<10 {
		return nil, fmt.Errorf("%w: encoded worker control exceeds 64 KiB", ErrRejected)
	}
	return body, nil
}

func interactive(stage string) bool {
	return stage == "omp" || stage == "tool" || stage == "approval"
}

func (l *ledger) control(ctx context.Context, id string, c omp.Control) error {
	body, err := encodeControl(c)
	if err != nil {
		return err
	}
	if c.Kind == "cancel" {
		// A lost start may be delayed in transit. A cancellation received
		// first reserves a tombstone, so even that delayed start cannot
		// run. A completed receipt wins over a late cancellation.
		ts := now()
		_, err = l.db.ExecContext(ctx, `INSERT INTO attempts
			(id,digest,task,session,state,stage,heartbeat,progress,cancel)
			VALUES(?,'','','','canceled','queued',?,?,1)
			ON CONFLICT(id) DO UPDATE SET cancel=1,
			state=CASE WHEN state='queued' THEN 'canceled' ELSE state END,
			payload=CASE WHEN state='queued' THEN NULL ELSE payload END
			`, id, ts, ts)
		return err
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
		return errControlConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// The immediate transaction serializes admission with stage changes.
	// Replays above keep their original outcome even after the turn closes.
	var state, stage string
	var canceled bool
	err = tx.QueryRowContext(ctx, "SELECT state,stage,cancel FROM attempts WHERE id=?", id).Scan(&state, &stage, &canceled)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	switch {
	case canceled || state != Running && state != Queued:
		return fmt.Errorf("%w: worker inbox is closed", ErrRejected)
	case state == Queued || stage == "prepare" || stage == "review":
		return errors.New("worker inbox is not ready")
	case !interactive(stage):
		return fmt.Errorf("%w: OMP is not active at this stage", ErrRejected)
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO inbox(attempt,key,digest,body)
		SELECT ?,?,?,? WHERE (SELECT count(*) FROM inbox WHERE attempt=? AND body IS NOT NULL)<256`,
		id, key, digest(body), body, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return errors.New("worker inbox is full")
	}
	return tx.Commit()
}

// Keep replay keys but retire private message bodies in the same transaction
// as the terminal receipt. A lost executor can leave delivery uncertain too.
func finishInbox(ctx context.Context, tx *sql.Tx, id string, s *Snapshot) error {
	res, err := tx.ExecContext(ctx, `UPDATE inbox SET body=NULL WHERE attempt=? AND body IS NOT NULL
		AND EXISTS(SELECT 1 FROM attempts WHERE id=? AND state='running')`, id, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return err
	}
	message := "OMP could not confirm delivery of a queued control message. Check the transcript before resending."
	if n > 1 {
		message = fmt.Sprintf("OMP could not confirm delivery of %d queued control messages. Check the transcript before resending.", n)
	}
	data, err := json.Marshal(omp.Event{Kind: "error", Text: message})
	if err != nil {
		return err
	}
	if err := writeEvent(ctx, tx, id, data, "", false); !errors.Is(err, errEventLimit) {
		return err
	}
	// A full log must not prevent the final receipt.
	if s.Error != "" {
		s.Error += "\n"
	}
	s.Error += message
	return nil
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
	var stage string
	if err := l.db.QueryRowContext(ctx, "SELECT cancel,stage FROM attempts WHERE id=? AND state='running'", id).Scan(&cancel, &stage); err != nil {
		return err
	}
	if cancel {
		return errCanceled
	}
	if !interactive(stage) {
		return nil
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
