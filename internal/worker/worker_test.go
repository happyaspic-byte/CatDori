package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/flock"
	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/omp"
)

// Exercise the same executable/argv boundary used by the CLI. The test
// command records its worker PID once and blocks until explicitly released.
func TestMain(m *testing.M) {
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "worker-agent":
			if err := Agent(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(2)
			}
			os.Exit(0)
		case "check-task":
			os.Exit(checkTask(os.Args[2:]))
		}
	}
	os.Exit(m.Run())
}

func checkTask(args []string) int {
	if len(args) != 2 {
		return 2
	}
	f, err := os.OpenFile(args[0], os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return 3
	}
	_, err = fmt.Fprintln(f, os.Getppid())
	if f.Close() != nil || err != nil {
		return 4
	}
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(args[1]); err == nil {
			if string(data) == "ok" {
				return 0
			}
			return 7
		}
		time.Sleep(25 * time.Millisecond)
	}
	return 8
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tmp(t testing.TB) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

func local(t testing.TB) Target {
	t.Helper()
	return Target{Root: tmp(t), StateDir: filepath.Join(tmp(t), "private data #1")}
}

func probe(t *testing.T, target Target) Target {
	t.Helper()
	h, err := Probe(t.Context(), target)
	must(t, err)
	if h.Identity == "" || h.OS == "" || h.Arch == "" || h.CPUs < 1 || h.DiskMB == 0 ||
		h.RAMMB == 0 || h.FreeMB > h.RAMMB || h.CPU < 0 || h.CPU > 100 || h.Tools["git"] == "" {
		t.Fatalf("incomplete sample: %+v", h)
	}
	target.Identity = h.Identity
	return target
}

func open(t testing.TB, target Target) *ledger {
	t.Helper()
	conf, err := defaults(target)
	must(t, err)
	l, err := openLedger(t.Context(), conf.StateDir)
	must(t, err)
	t.Cleanup(func() { l.db.Close() })
	return l
}

func TestIdentityScopeAndProtocol(t *testing.T) {
	ctx := t.Context()
	target := probe(t, local(t))
	bad := target
	bad.Identity = token()
	if _, err := Probe(ctx, bad); !errors.Is(err, ErrIdentity) {
		t.Fatalf("unrecognized identity: %v", err)
	}
	_, err := Poll(ctx, target, "missing", 0)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown attempt: %v", err)
	}
	j := Job{TaskID: "task", Prompt: "message"}
	for _, dir := range []string{"", "..", tmp(t)} {
		// A rejected ID is bound to its original request, including the path.
		j.ID, j.Dir = token(), dir
		if _, err := Start(ctx, target, j); !errors.Is(err, ErrRejected) {
			t.Fatalf("outside root accepted (%s): %v", dir, err)
		}
	}
	if runtime.GOOS != "windows" {
		must(t, os.Symlink(tmp(t), filepath.Join(target.Root, "escape")))
		j.ID, j.Dir = token(), "escape"
		if _, err := Start(ctx, target, j); !errors.Is(err, ErrRejected) {
			t.Fatalf("symlink accepted: %v", err)
		}
	}
	j.Dir = "."
	j.ID = "../abc"
	if _, err := Start(ctx, target, j); !errors.Is(err, ErrRejected) {
		t.Fatalf("bad ID accepted: %v", err)
	}
	for _, host := range []string{"-oProxyCommand", "x y", "x@-h", "x@foo@bar", "user@foo:22", "x\ny", "host;echo"} {
		if Validate(Target{Host: host, Root: "/tmp"}) == nil {
			t.Fatalf("invalid SSH destination %q accepted", host)
		}
	}
	for _, host := range []string{"name@alias", "127.0.0.1", "local-host", "user@::1"} {
		must(t, Validate(Target{Host: host, Root: "/tmp"}))
	}
	for _, input := range []string{"", "{}", `{"version":2}`, `{"version":1,"foo":"x"}`, `{"version":1} {}`} {
		var buf bytes.Buffer
		if err := serve(strings.NewReader(input), &buf, ""); err == nil || buf.Len() != 0 {
			t.Fatal("accepted malformed frame")
		}
	}
	var buf bytes.Buffer
	data, err := json.Marshal(request{Version: protocol, Op: "probe", Root: tmp(t)})
	must(t, err)
	must(t, serve(bytes.NewReader(data), &buf, target.Root))
	var r response
	must(t, decode(buf.Bytes(), &r))
	if r.Error == "" {
		t.Fatal("forced-command root bypassed")
	}
}

func TestProjectPathRejectsAliasesBelowRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires an unprivileged POSIX symlink")
	}
	root := tmp(t)
	alias := filepath.Join(tmp(t), "root-link")
	must(t, os.Symlink(root, alias))
	project := filepath.Join(root, "team", "project")
	must(t, os.MkdirAll(project, 0700))
	must(t, os.Symlink("team", filepath.Join(root, "team-link")))
	must(t, os.Symlink(project, filepath.Join(root, "project-link")))
	for _, dir := range []string{"team/project", project, filepath.Join(alias, "team", "project")} {
		got, err := projectPath(alias, dir)
		must(t, err)
		if got != project {
			t.Fatalf("root alias produced %q instead of %q", got, project)
		}
	}
	for _, dir := range []string{"project-link", "team-link/project", filepath.Join(alias, "project-link"), filepath.Join(root, "team-link", "project")} {
		if _, err := projectPath(alias, dir); err == nil || !strings.Contains(err.Error(), "symlinks") {
			t.Fatalf("project alias %q was not rejected: %v", dir, err)
		}
	}
	if _, err := projectPath("", filepath.Join(root, "project-link")); err == nil {
		t.Fatal("accepted a symlink at a previously canonicalized local path")
	}
	if got, err := projectPath("", project); err != nil || got != project {
		t.Fatalf("canonical local path rejected: %q %v", got, err)
	}
	t.Setenv("CATDORI_WORKER_STATE", filepath.Join(tmp(t), "state"))
	data, err := json.Marshal(request{Version: protocol, Op: "probe", Root: alias})
	must(t, err)
	var buf bytes.Buffer
	must(t, serve(bytes.NewReader(data), &buf, root))
	var r response
	must(t, decode(buf.Bytes(), &r))
	if r.Error != "" || r.Host.Identity == "" {
		t.Fatalf("forced command rejected configured root alias: %s", r.Error)
	}
}

func TestConcurrentFirstConnection(t *testing.T) {
	target := local(t)
	errs := make(chan error, 16)
	ids := make(chan string, 16)
	start := make(chan struct{})
	for range cap(ids) {
		go func() {
			<-start
			conf, err := defaults(target)
			if err != nil {
				errs <- err
				return
			}
			l, err := openLedger(t.Context(), conf.StateDir)
			if err != nil {
				errs <- err
				return
			}
			ids <- l.identity
			errs <- l.db.Close()
		}()
	}
	close(start)
	for range cap(ids) {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
	close(ids)
	var id string
	for next := range ids {
		if next == "" || (id != "" && next != id) {
			t.Fatal("worker identity did not persist")
		}
		id = next
	}
}

func TestLedgerInitializationWait(t *testing.T) {
	conf, err := defaults(local(t))
	must(t, err)
	lock := flock.New(filepath.Join(conf.StateDir, "initialize.lock"), flock.SetPermissions(0600))
	must(t, lock.Lock())
	defer lock.Unlock()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if l, err := openLedger(ctx, conf.StateDir); !errors.Is(err, context.DeadlineExceeded) {
		if l != nil {
			l.db.Close()
		}
		t.Fatalf("open did not respect the waiting caller's deadline: %v", err)
	}
	must(t, lock.Unlock())
	first := open(t, conf)
	// Regular reads must not queue behind an initializer.
	must(t, lock.Lock())
	again := open(t, conf)
	if again.identity == "" || again.identity != first.identity {
		t.Fatal("worker identity changed after interrupted first use")
	}
}

func TestEventLedgerAndRetention(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	j := Job{ID: "run1", TaskID: "task1", Session: "main", Dir: ".", Prompt: "hello"}
	must(t, l.reserve(ctx, target, j))
	retry := j
	retry.Prompt = "changed"
	if err := l.reserve(ctx, target, retry); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	retry.ID = "run2"
	if err := l.reserve(ctx, target, retry); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	retry.TaskID = "task2"
	if err := l.reserve(ctx, target, retry); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	_, err := l.db.Exec("UPDATE attempts SET state='running' WHERE id=?", j.ID)
	must(t, err)
	for i := range 260 {
		must(t, l.appendEvent(ctx, j.ID, omp.Event{Kind: "assistant", Text: strconv.Itoa(i)}))
	}
	must(t, l.appendEvent(ctx, j.ID, omp.Event{Kind: "approval", ID: "dialog", Text: "allow?"}))
	if l.ack(ctx, j.ID, 261) == nil {
		t.Fatal("acked running job")
	}
	c := omp.Control{Kind: "answer", Approved: true, ID: "dialog"}
	must(t, l.control(ctx, j.ID, c))
	must(t, l.control(ctx, j.ID, c))
	change := c
	change.Approved = false
	if err := l.control(ctx, j.ID, change); !errors.Is(err, ErrConflict) {
		t.Fatal("changed answer accepted", err)
	}
	inbox := make(chan omp.Control, 2)
	must(t, l.deliver(ctx, j.ID, inbox))
	must(t, l.control(ctx, j.ID, c))
	must(t, l.deliver(ctx, j.ID, inbox))
	if len(inbox) != 1 || <-inbox != c {
		t.Fatal("control delivery not idempotent")
	}
	must(t, l.finish(ctx, j.ID, Running, Snapshot{State: Succeeded, Result: omp.Result{Text: "done"}}))
	cursor := int64(0)
	for pages := 0; ; pages++ {
		s, err := l.status(ctx, j.ID, cursor)
		must(t, err)
		if s.State != Succeeded || s.Result.Text != "done" || len(s.Events) == 0 || pages > 2 {
			t.Fatalf("unexpected receipt, page %d", pages)
		}
		for _, e := range s.Events {
			if e.Seq != cursor+1 || cursor < 260 && e.Event.Text != strconv.Itoa(int(cursor)) {
				t.Fatal("unordered events")
			}
			cursor++
		}
		if cursor != s.Cursor {
			t.Fatal("cursor mismatch")
		}
		if !s.More {
			break
		}
	}
	if cursor != 261 || l.ack(ctx, j.ID, 260) == nil {
		t.Fatal("incorrect final cursor accepted")
	}
	must(t, l.ack(ctx, j.ID, cursor))
	must(t, l.ack(ctx, j.ID, cursor))
	must(t, l.prune(ctx))
	if _, err := l.status(ctx, j.ID, 0); err != nil {
		t.Fatal("recent receipt unexpectedly pruned", err)
	}
	_, err = l.db.Exec("UPDATE attempts SET ack=1 WHERE id=?", j.ID)
	must(t, err)
	must(t, l.prune(ctx))
	must(t, l.reserve(ctx, target, j))
	if _, err := l.status(ctx, j.ID, 0); !errors.Is(err, ErrPruned) {
		t.Fatal("missed tombstone", err)
	}
}

func TestValidateControl(t *testing.T) {
	for _, c := range []omp.Control{
		{Kind: "state"}, {Kind: "cancel"}, {Kind: "compact"},
		{Kind: "steer", Text: "Please report progress"},
		{Kind: "model", Model: "provider/name"}, {Kind: "model", Thinking: "high"},
		{Kind: "answer", ID: "원격 선택지", Approved: true, Text: "답변"},
	} {
		must(t, ValidateControl(c))
	}
	c := omp.Control{Kind: "answer", ID: "dialog", Text: "a"}
	body, err := json.Marshal(c)
	must(t, err)
	c.Text += strings.Repeat("x", (64<<10)-len(body))
	must(t, ValidateControl(c))
	c.Text += "x"
	for _, invalid := range []omp.Control{
		c, {Kind: "unknown"}, {Kind: "answer"}, {Kind: "steer", Text: "/model"},
		{Kind: "model", Model: "missing-provider"}, {Kind: "model", Thinking: "unknown"},
		{Kind: "answer", ID: "dialog", Text: strings.Repeat("<", 11_000)},
		{Kind: "cancel", ID: strings.Repeat("a", 64<<10)},
	} {
		if err := ValidateControl(invalid); !errors.Is(err, ErrRejected) {
			t.Fatalf("invalid %q control was not rejected: %v", invalid.Kind, err)
		}
	}
}

func checkControlReplay(t *testing.T, target Target, id string) {
	t.Helper()
	c := omp.Control{Kind: "steer", ID: "note", Text: "progress"}
	must(t, Control(t.Context(), target, id, c))
	must(t, Control(t.Context(), target, id, c))
	c.Text = "changed"
	if err := Control(t.Context(), target, id, c); !errors.Is(err, ErrConflict) || !errors.Is(err, ErrRejected) {
		t.Fatal("conflicting command was not permanently rejected", err)
	}
	if err := Control(t.Context(), target, id, omp.Control{Kind: "answer"}); !errors.Is(err, ErrRejected) {
		t.Fatal("invalid command was not permanently rejected", err)
	}
}

func TestControlLifecycle(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	j := Job{ID: token(), TaskID: token(), Dir: ".", Prompt: "hello"}
	c := omp.Control{Kind: "state", ID: "status"}
	if err := Control(ctx, target, j.ID, c); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing attempt", err)
	}
	must(t, l.reserve(ctx, target, j))
	if err := Control(ctx, target, j.ID, c); err == nil || errors.Is(err, ErrRejected) {
		t.Fatal("queued command should be retried", err)
	}
	_, err := l.db.Exec("UPDATE attempts SET state='running',stage='omp' WHERE id=?", j.ID)
	must(t, err)
	checkControlReplay(t, target, j.ID)
	// The replayed note occupies one slot. Repeat delivery did not
	// consume a slot, and cancellation must bypass a full inbox.
	for i := range 255 {
		must(t, l.control(ctx, j.ID, omp.Control{Kind: "state", ID: strconv.Itoa(i)}))
	}
	if err := Control(ctx, target, j.ID, c); err == nil || errors.Is(err, ErrRejected) {
		t.Fatal("full inbox should cause a retry", err)
	}
	must(t, Control(ctx, target, j.ID, omp.Control{Kind: "cancel"}))
	if err := Control(ctx, target, j.ID, c); !errors.Is(err, ErrRejected) {
		t.Fatal("new command for canceled attempt should not be retried", err)
	}
}

func TestCancelFencesLateLaunch(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	j := Job{ID: "late", TaskID: "task", Dir: ".", Prompt: "do not start"}
	must(t, Control(ctx, target, j.ID, omp.Control{Kind: "cancel"}))
	s, err := Start(ctx, target, j)
	must(t, err)
	if s.State != Canceled || len(s.Events) != 0 {
		t.Fatalf("late start was not fenced: %+v", s)
	}
}

func initTestRepo(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "CatDori tests"}, {"config", "user.email", "test@example.invalid"}, {"commit", "--allow-empty", "--no-gpg-sign", "-qm", "seed"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = omp.Environment(os.Environ())
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v %s", args[0], err, out)
		}
	}
}

func fixture(t *testing.T, target Target) Job {
	t.Helper()
	root := target.Root
	initTestRepo(t, root)
	trees := filepath.Join(target.StateDir, "trees", digest([]byte(root)))
	w, err := gitops.Prepare(t.Context(), root, trees, "job", "HEAD")
	must(t, err)
	exe, err := os.Executable()
	must(t, err)
	stage := tmp(t)
	return Job{ID: token(), TaskID: "job", Dir: ".", Mode: "verify", SHA: w.SHA, Test: []string{exe, "check-task", filepath.Join(stage, "starts"), filepath.Join(stage, "gate")}}
}

func releaseCheck(t *testing.T, j Job) {
	t.Helper()
	// Publish the marker atomically so checkTask cannot read an empty file.
	gate := j.Test[3]
	must(t, os.WriteFile(gate+".ready", []byte("ok"), 0600))
	must(t, os.Rename(gate+".ready", gate))
}

func await(ctx context.Context, t *testing.T, target Target, j Job, receipt bool) Snapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for {
		s, err := Poll(ctx, target, j.ID, 0)
		must(t, err)
		if s.Terminal() {
			if !receipt {
				t.Fatalf("job ended before command started: %+v", s)
			}
			return s
		}
		if !receipt && s.Stage == "verify" {
			if b, err := os.ReadFile(j.Test[2]); err == nil && strings.Contains(string(b), "\n") {
				return s
			}
		}
		select {
		case <-ctx.Done():
			t.Fatalf("worker did not respond, stage %q", s.Stage)
		case <-time.After(70 * time.Millisecond):
		}
	}
}

func starts(t *testing.T, j Job) int {
	t.Helper()
	data, err := os.ReadFile(j.Test[2])
	must(t, err)
	if strings.Count(string(data), "\n") != 1 {
		t.Fatalf("multiple starts (%s)", data)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	must(t, err)
	return pid
}

func TestConcurrentDispatchAndExactCommit(t *testing.T) {
	target := probe(t, local(t))
	j := fixture(t, target)
	ctx := t.Context()
	startCtx, stop := context.WithTimeout(ctx, 30*time.Second)
	defer stop()
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			s, err := Start(startCtx, target, j)
			if err != nil || s.ID != j.ID || s.Identity != target.Identity {
				t.Errorf("start: %v, %+v", err, s)
			}
		})
	}
	wg.Wait()
	stop() // Detached verification must outlive every dispatching context.
	await(ctx, t, target, j, false)
	releaseCheck(t, j)
	s := await(ctx, t, target, j, true)
	if s.State != Succeeded || s.Test == nil || s.Test.SHA != j.SHA || !s.Test.Passed || s.SHA != j.SHA {
		t.Fatalf("missing commit evidence: %+v", s)
	}
	must(t, Ack(ctx, target, j.ID, s.Cursor))
	must(t, Control(ctx, target, j.ID, omp.Control{Kind: "cancel"}))
	s, err := Start(ctx, target, j)
	must(t, err)
	if s.State != Succeeded {
		t.Fatal("late cancel or duplicate start overwrote result")
	}
	j.ID = token()
	j.SHA = strings.Repeat("a", 40)
	_, err = Start(ctx, target, j)
	must(t, err)
	if s := await(ctx, t, target, j, true); s.State != Failed || s.Test != nil {
		t.Fatalf("verified a stale commit: %+v", s)
	}
	starts(t, j)
}

func TestRecoverBetweenReserveAndSpawnAndCancel(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	j := fixture(t, target)
	l := open(t, target)
	must(t, l.reserve(ctx, target, j))
	must(t, l.db.Close())
	await(ctx, t, target, j, false)
	must(t, Control(ctx, target, j.ID, omp.Control{Kind: "cancel"}))
	s := await(ctx, t, target, j, true)
	if s.State != Canceled || s.Test != nil && s.Test.Passed {
		t.Fatalf("cancel failed: %+v", s)
	}
	starts(t, j)
}

func TestWorkerCrashNeverReplays(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX worker termination test")
	}
	ctx := t.Context()
	target := local(t)
	j := fixture(t, target)
	_, err := Start(ctx, target, j)
	must(t, err)
	await(ctx, t, target, j, false)
	// PID is supplied by this test's own child, in its private temporary directory.
	pid := starts(t, j)
	if pid <= 1 || pid == os.Getpid() {
		t.Fatalf("invalid test executor PID %d", pid)
	}
	p, err := os.FindProcess(pid)
	must(t, err)
	must(t, p.Kill())
	p.Release()
	releaseCheck(t, j)
	if s := await(ctx, t, target, j, true); s.State != Lost {
		t.Fatalf("crash unrecognized: %+v", s)
	}
	replay, err := Start(ctx, target, j)
	must(t, err)
	if replay.State != Lost {
		t.Fatalf("replayed lost attempt: %+v", replay)
	}
	starts(t, j)
}

func TestConcurrentToolStagesAndLease(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	j := Job{ID: "progress", TaskID: "progress", Dir: ".", Prompt: "build"}
	must(t, l.reserve(ctx, target, j))
	lock := l.lease(j.ID)
	held, err := lock.TryLock()
	must(t, err)
	if !held {
		t.Fatal("cannot claim executor lease")
	}
	defer lock.Close()
	_, err = l.db.Exec("UPDATE attempts SET state='running' WHERE id=?", j.ID)
	must(t, err)
	event := func(kind, id, expected string) Snapshot {
		t.Helper()
		must(t, l.appendEvent(ctx, j.ID, omp.Event{Kind: kind, ID: id}))
		s, err := l.status(ctx, j.ID, 0)
		must(t, err)
		if s.Stage != expected {
			t.Fatalf("stage after %s was %q, expected %q", kind, s.Stage, expected)
		}
		return s
	}
	event("tool_start", "long-build", "tool")
	event("tool_start", "short-test", "tool")
	event("tool_end", "short-test", "tool")
	event("assistant", "message", "tool")
	event("question", "interactive", "approval")
	event("tool_update", "long-build", "approval")
	event("approval", "write", "approval")
	event("dialog_closed", "interactive", "approval")
	must(t, l.control(ctx, j.ID, omp.Control{Kind: "answer", ID: "write", Approved: true}))
	must(t, l.deliver(ctx, j.ID, make(chan omp.Control, 1)))
	before := event("tool_update", "long-build", "tool")
	after := event("state", "", "tool")
	if !before.Progress.Equal(after.Progress) {
		t.Fatal("heartbeat was incorrectly counted as work")
	}
	event("tool_end", "long-build", "omp")
	// The monitor cannot equate a stale heartbeat with certain process death.
	_, err = l.db.Exec("UPDATE attempts SET heartbeat=1 WHERE id=?", j.ID)
	must(t, err)
	must(t, l.reap(ctx))
	s, err := l.status(ctx, j.ID, 0)
	must(t, err)
	if s.State != Running {
		t.Fatal("reaped a live process")
	}
	must(t, lock.Close())
	must(t, l.reap(ctx))
	s, err = l.status(ctx, j.ID, 0)
	must(t, err)
	if s.State != Lost {
		t.Fatal("executor disappearance not detected")
	}
}

func TestLedgerProtection(t *testing.T) {
	ctx := t.Context()
	target := local(t)
	l := open(t, target)
	_, err := l.db.Exec("PRAGMA user_version=999")
	must(t, err)
	must(t, l.db.Close())
	if _, err := Probe(ctx, target); err == nil || !strings.Contains(err.Error(), "unsupported worker ledger") {
		t.Fatal("accepted an unknown schema", err)
	}
	if runtime.GOOS != "windows" {
		path := filepath.Join(target.StateDir, "worker.sqlite")
		must(t, os.Chmod(path, 0644))
		if _, err := Probe(ctx, target); err == nil || !strings.Contains(err.Error(), "private") {
			t.Fatal("accepted a non-private ledger", err)
		}
	}
}

func TestInvalidWorkerAssignment(t *testing.T) {
	target := local(t)
	for _, j := range []Job{
		{Mode: "unsupported"},
		{Mode: "verify", SHA: strings.Repeat("e", 40)},
		{Mode: "push"},
		{Mode: "rollback"},
		{Mode: "review"},
		{Prompt: "try", ReadOnly: true, Worktree: true, Commit: true},
		{Prompt: "try", Commit: true},
		{Prompt: "try", TimeoutSec: -1},
		{Prompt: "try", MaxCost: -1},
		{Prompt: "try", TurnBudget: -1},
		{},
	} {
		j.ID, j.TaskID, j.Dir = token(), token(), "."
		if _, err := Start(t.Context(), target, j); !errors.Is(err, ErrRejected) {
			t.Fatalf("accepted invalid %q assignment: %v", j.Mode, err)
		}
	}
	for _, root := range []string{"/", "/a/..", "relative", "", "/line\nbreak"} {
		if Validate(Target{Host: "east", Root: root}) == nil {
			t.Fatalf("invalid root %q accepted", root)
		}
	}
}

func BenchmarkWorkerLedgerEvent(b *testing.B) {
	ctx := b.Context()
	t := local(b)
	l := open(b, t)
	j := Job{ID: "event", TaskID: "task", Dir: ".", Prompt: "benchmark"}
	must(b, l.reserve(ctx, t, j))
	_, err := l.db.Exec("UPDATE attempts SET state='running' WHERE id=?", j.ID)
	must(b, err)
	e := omp.Event{Kind: "tool_update", ID: "build", Tool: "bash"}
	b.ReportAllocs()
	for b.Loop() {
		if err := l.appendEvent(ctx, j.ID, e); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkLocalPoll(b *testing.B) {
	ctx := b.Context()
	t := local(b)
	l := open(b, t)
	j := Job{ID: "poll", TaskID: "task", Dir: ".", Prompt: "benchmark"}
	must(b, l.reserve(ctx, t, j))
	must(b, l.finish(ctx, j.ID, Queued, Snapshot{State: Succeeded}))
	b.ReportAllocs()
	for b.Loop() {
		if s, err := Poll(ctx, t, j.ID, 0); err != nil || s.State != Succeeded {
			b.Fatalf("invalid poll: %v %s", err, s.State)
		}
	}
}
