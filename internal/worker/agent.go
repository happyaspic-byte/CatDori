package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

func handle(ctx context.Context, target Target, q request) (response, error) {
	var r response
	t, err := defaults(target)
	if err != nil {
		return r, err
	}
	l, err := openLedger(ctx, t.StateDir)
	if err != nil {
		return r, err
	}
	defer l.db.Close()
	if t.Identity != "" && t.Identity != l.identity {
		return r, ErrIdentity
	}
	if q.Op == "probe" {
		if err := l.prune(ctx); err != nil {
			return r, err
		}
		if err := l.reap(ctx); err != nil {
			return r, err
		}
		r.Host, err = sample(ctx, t)
		if err != nil {
			return r, err
		}
		r.Host.Identity = l.identity
		err = l.db.QueryRowContext(ctx, "SELECT count(*) FROM attempts WHERE state IN ('queued','running')").Scan(&r.Host.Active)
		return r, err
	}
	if q.Op == "inspect" {
		var dir string
		if q.Dir == "." || q.Dir == "" {
			dir, err = privateDir(filepath.Join(t.StateDir, "probe"))
		} else {
			dir, err = projectPath(t.Root, q.Dir)
		}
		if err != nil {
			return r, err
		}
		if !installedSuperkit(t.SuperkitPath) {
			t.SuperkitPath = ""
		}
		r.OMP, err = omp.ProbeWithSuperkit(ctx, t.OMP, dir, t.SuperkitPath)
		return r, err
	}
	if !safeID.MatchString(q.ID) {
		return r, fmt.Errorf("%w: invalid attempt ID", ErrRejected)
	}
	switch q.Op {
	case "ack":
		return r, l.ack(ctx, q.ID, q.After)
	case "control":
		if q.Control == nil {
			return r, fmt.Errorf("%w: missing worker control", ErrRejected)
		}
		return r, l.control(ctx, q.ID, *q.Control)
	case "start":
		if q.Job == nil || q.Job.ID != q.ID {
			return r, fmt.Errorf("%w: missing worker assignment", ErrRejected)
		}
		if err := l.reserve(ctx, t, *q.Job); err != nil {
			return r, err
		}
	case "poll":
	default:
		return r, errors.New("unsupported worker operation")
	}
	if err := l.reconcile(ctx, q.ID); err != nil {
		return r, err
	}
	r.Status, err = l.status(ctx, q.ID, q.After)
	return r, err
}

func (l *ledger) lease(id string) *flock.Flock {
	return flock.New(filepath.Join(l.dir, "lease-"+digest([]byte(id))), flock.SetPermissions(0600))
}

// Mark running attempts lost only after obtaining their OS lease. An old
// heartbeat, missing SSH reply or reused PID cannot authorize a relaunch.
func (l *ledger) orphan(ctx context.Context, id string) error {
	lock := l.lease(id)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return err
	}
	defer lock.Close()
	return l.finish(ctx, id, Running, Snapshot{
		State: Lost, Error: "worker exited without a receipt; inspect session and worktree before retrying",
	})
}

func (l *ledger) reap(ctx context.Context) error {
	rows, err := l.db.QueryContext(ctx, `SELECT id FROM attempts
		WHERE state IN ('queued','running') AND state='running' AND heartbeat<?`,
		time.Now().Add(-10*time.Second).UnixNano())
	if err != nil {
		return err
	}
	// Release our one SQLite connection before attempting any updates.
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := l.orphan(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (l *ledger) reconcile(ctx context.Context, id string) error {
	var state string
	var launches int
	var launched int64
	err := l.db.QueryRowContext(ctx,
		"SELECT state,launches,launched FROM attempts WHERE id=?", id).Scan(&state, &launches, &launched)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if state == Running {
		return l.orphan(ctx, id)
	}
	// If a caller died between recording the assignment and starting the
	// process, another Start/Poll can safely try again. No caller can move a
	// running row back to queued. Several children may race, only one claims.
	if state != Queued || time.Since(time.Unix(0, launched)) < 5*time.Second {
		return nil
	}
	if launches >= 3 {
		return l.finish(ctx, id, Queued, Snapshot{State: Failed, Error: "worker executor failed to start after 3 attempts"})
	}
	res, err := l.db.ExecContext(ctx, `UPDATE attempts SET launches=launches+1,launched=?
		WHERE state='queued' AND id=? AND launches=?`, now(), id, launches)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil
	}
	if err := spawn(l.dir, l.identity, id); err != nil {
		return l.finish(ctx, id, Queued, Snapshot{State: Failed, Error: "start worker executor: " + redact.Text(err.Error())})
	}
	return nil
}

func spawn(dir, identity, id string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "worker-agent", "--run", dir, identity, id)
	cmd.Dir = dir
	cmd.Env = omp.Environment(os.Environ())
	detach(cmd)
	// No inherited SSH pipes or controlling terminal. A disconnect after
	// this point does not cancel the claimed attempt.
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func execute(dir, identity, id string) error {
	if !safeID.MatchString(id) {
		return errors.New("invalid executor attempt ID")
	}
	if canonical, err := privateDir(dir); err != nil || canonical != dir {
		return errors.New("invalid executor state directory")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	l, err := openLedger(ctx, dir)
	if err != nil {
		return err
	}
	defer l.db.Close()
	if identity != l.identity {
		return ErrIdentity
	}
	lock := l.lease(id)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return err
	}
	defer lock.Close()
	var data []byte
	ts := now()
	err = l.db.QueryRowContext(ctx, `UPDATE attempts SET state='running',stage='prepare',
		heartbeat=?,progress=? WHERE id=? AND state='queued' AND cancel=0 RETURNING payload`, ts, ts, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var a assignment
	var s Snapshot
	if err = json.Unmarshal(data, &a); err == nil {
		if a.Job.ID != id {
			err = ErrConflict
		} else {
			s, err = l.run(ctx, a)
		}
	}
	switch {
	case err == nil:
		s.State = Succeeded
	case errors.Is(err, errCanceled):
		s.State, s.Error = Canceled, errCanceled.Error()
	default:
		s.State, s.Error = Failed, redact.Text(err.Error())
	}
	s.Result.Text = redact.Text(s.Result.Text)
	// Receipt writes are intentionally independent of a canceled turn.
	return l.finish(context.Background(), id, Running, s)
}
