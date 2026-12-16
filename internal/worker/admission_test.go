package worker

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/omp"
)

func TestRejectedStartFencesDelayedDispatch(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	j := Job{ID: "delayed", TaskID: "write", Dir: "project", Session: "writer", Prompt: "Update the report"}
	if _, err := Start(ctx, target, j); !errors.Is(err, ErrRejected) {
		t.Fatalf("missing project returned %v", err)
	}
	// Restore the checkout after a retransmission was rejected but before
	// the original request, already in flight, reaches the worker.
	must(t, os.Mkdir(filepath.Join(target.Root, j.Dir), 0700))
	s, err := Poll(ctx, target, j.ID, 0)
	must(t, err)
	if s.State != Failed || s.Error == "" || !s.Terminal() {
		t.Fatalf("no durable admission failure: %+v", s)
	}
	must(t, Control(ctx, target, j.ID, omp.Control{Kind: "cancel"}))
	again, err := Start(ctx, target, j)
	must(t, err)
	if again.State != Failed || again.Error != s.Error || !again.Heartbeat.Equal(s.Heartbeat) {
		t.Fatalf("delayed dispatch replaced the rejection: %+v", again)
	}
	changed := j
	changed.Prompt = "A different request"
	if _, err := Start(ctx, target, changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed request reused a rejected ID: %v", err)
	}
	l := open(t, target)
	var launches int
	var payload []byte
	var hash string
	must(t, l.db.QueryRow("SELECT digest,payload,launches FROM attempts WHERE id=?", j.ID).Scan(&hash, &payload, &launches))
	if hash == "" || payload != nil || launches != 0 {
		t.Fatal("rejected assignment retained its payload, lost the digest or spawned a process")
	}
	// A deliberate retry can use the restored checkout and the same session.
	j.ID = "fresh"
	must(t, l.reserve(ctx, target, j))
}

func TestAdmissionRaceKeepsWinningReservation(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l, peer := open(t, target), open(t, target)
	j := Job{ID: "accepted", TaskID: "write", Dir: ".", Prompt: "Update the report"}
	must(t, l.reserve(ctx, target, j))
	var hash string
	must(t, l.db.QueryRow("SELECT digest FROM attempts WHERE id=?", j.ID).Scan(&hash))
	// Simulate a peer that observed the same empty ledger before admission
	// but failed its directory check after the winner reserved the ID.
	must(t, peer.reject(ctx, j.ID, hash, os.ErrNotExist))
	if err := peer.reject(ctx, j.ID, "different", os.ErrNotExist); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed assignment did not conflict with accepted request: %v", err)
	}
	got, err := peer.status(ctx, j.ID, 0)
	must(t, err)
	if got.State != Queued {
		t.Fatal("rejection overwrote a concurrent admission")
	}
	must(t, l.control(ctx, "cancel-first", omp.Control{Kind: "cancel"}))
	must(t, peer.reject(ctx, "cancel-first", hash, os.ErrNotExist))
	got, err = peer.status(ctx, "cancel-first", 0)
	must(t, err)
	if got.State != Canceled {
		t.Fatal("rejection overwrote a cancellation")
	}
	// Failure to record a refusal cannot be reported as definitive.
	_, err = peer.db.Exec("PRAGMA query_only=ON")
	must(t, err)
	j.ID, j.Dir = "unrecorded", "missing"
	if err := peer.reserve(ctx, target, j); err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("ledger write failure returned %v", err)
	}
}

func TestControlWindow(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	j := Job{ID: "write", TaskID: "report", Dir: ".", Mode: "run", Worktree: true, Commit: true, Test: []string{"make", "check"}, Prompt: "Update the report"}
	must(t, l.reserve(ctx, target, j))
	_, err := l.db.Exec("UPDATE attempts SET state='running',stage='prepare' WHERE id=?", j.ID)
	must(t, err)
	for _, stage := range []string{"prepare", "review"} {
		must(t, l.enter(ctx, j.ID, stage))
		if err := l.control(ctx, j.ID, omp.Control{Kind: "state", ID: "early"}); err == nil || errors.Is(err, ErrRejected) {
			t.Fatalf("%s should allow a later retry, got %v", stage, err)
		}
	}
	for _, stage := range []string{"omp", "tool", "approval"} {
		must(t, l.enter(ctx, j.ID, stage))
		must(t, l.control(ctx, j.ID, omp.Control{Kind: "state", ID: stage}))
	}
	for _, stage := range []string{"finalize", "commit", "verify", "push", "cleanup", "rollback", "regression"} {
		must(t, l.enter(ctx, j.ID, stage))
		for _, control := range []omp.Control{
			{Kind: "steer", ID: "late", Text: "Include a summary"}, {Kind: "model", Model: "test/worker"},
			{Kind: "answer", ID: "dialog", Approved: true}, {Kind: "state"}, {Kind: "compact"},
		} {
			if err := l.control(ctx, j.ID, control); !errors.Is(err, ErrRejected) {
				t.Fatalf("late %s at %s was not permanently rejected: %v", control.Kind, stage, err)
			}
		}
	}
	// Idempotent replay and conflict detection must outlive the open window.
	must(t, l.control(ctx, j.ID, omp.Control{Kind: "state", ID: "omp"}))
	if err := l.control(ctx, j.ID, omp.Control{Kind: "state", ID: "omp", Text: "changed"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("changed replay returned %v", err)
	}
	must(t, l.control(ctx, j.ID, omp.Control{Kind: "cancel"}))
	if err := l.deliver(ctx, j.ID, make(chan omp.Control, 1)); !errors.Is(err, errCanceled) {
		t.Fatalf("cancel did not reach the executor after OMP: %v", err)
	}
}

func TestAcceptedControlOutlivesTurn(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	j := Job{ID: "run", TaskID: "one", Dir: ".", Prompt: "Write"}
	must(t, l.reserve(ctx, target, j))
	_, err := l.db.Exec("UPDATE attempts SET state='running',stage='omp' WHERE id=?", j.ID)
	must(t, err)
	note := omp.Control{Kind: "steer", ID: "race", Text: "private pending message"}
	must(t, l.control(ctx, j.ID, note))
	must(t, l.enter(ctx, j.ID, "verify"))
	inbox := make(chan omp.Control, 1)
	must(t, l.deliver(ctx, j.ID, inbox))
	if len(inbox) != 0 {
		t.Fatal("sent to an inbox after OMP exited")
	}
	for range 2 {
		must(t, l.finish(ctx, j.ID, Running, Snapshot{State: Succeeded, Result: omp.Result{Text: "original"}}))
	}
	s, err := l.status(ctx, j.ID, 0)
	must(t, err)
	if s.State != Succeeded || s.Result.Text != "original" || len(s.Events) != 1 || s.Cursor != 1 ||
		s.Events[0].Event.Kind != "error" || !strings.Contains(s.Events[0].Event.Text, "control") || strings.Contains(s.Events[0].Event.Text, note.Text) {
		t.Fatalf("missing or unsafe delivery warning in receipt: %+v", s)
	}
	must(t, l.control(ctx, j.ID, note))
	var pending int
	must(t, l.db.QueryRow("SELECT count(*) FROM inbox WHERE attempt=? AND body IS NOT NULL", j.ID).Scan(&pending))
	if pending != 0 || l.ack(ctx, j.ID, 0) == nil {
		t.Fatal("retained pending bodies or permitted acknowledgement without the warning")
	}
	must(t, l.ack(ctx, j.ID, 1))
}

func TestControlRaceWithTerminalReceipt(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l, peer := open(t, target), open(t, target)
	for range 12 {
		j := Job{ID: token(), TaskID: "one", Dir: ".", Prompt: "Write"}
		must(t, l.reserve(ctx, target, j))
		_, err := l.db.Exec("UPDATE attempts SET state='running',stage='omp' WHERE id=?", j.ID)
		must(t, err)
		start := make(chan struct{})
		result := make(chan error, 1)
		go func() {
			<-start
			result <- peer.control(ctx, j.ID, omp.Control{Kind: "compact", ID: "last"})
		}()
		close(start)
		must(t, l.finish(ctx, j.ID, Running, Snapshot{State: Succeeded}))
		err = <-result
		s, readErr := l.status(ctx, j.ID, 0)
		must(t, readErr)
		if err == nil && len(s.Events) != 1 || errors.Is(err, ErrRejected) && len(s.Events) != 0 {
			t.Fatalf("control returned %v with %d delivery warnings", err, len(s.Events))
		}
		if err != nil && !errors.Is(err, ErrRejected) {
			t.Fatal(err)
		}
	}
}

func TestUndeliveredControlAtLogLimit(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	j := Job{ID: "full", TaskID: "one", Dir: ".", Prompt: "Write"}
	must(t, l.reserve(ctx, target, j))
	_, err := l.db.Exec("UPDATE attempts SET state='running',stage='omp',bytes=? WHERE id=?", 128<<20, j.ID)
	must(t, err)
	must(t, l.control(ctx, j.ID, omp.Control{Kind: "compact", ID: "last"}))
	must(t, l.orphan(ctx, j.ID))
	s, err := l.status(ctx, j.ID, 0)
	must(t, err)
	if s.State != Lost || !strings.Contains(s.Error, "worker exited") || !strings.Contains(s.Error, "control") || s.Cursor != 0 {
		t.Fatalf("lost receipt or control warning at event limit: %+v", s)
	}
}
