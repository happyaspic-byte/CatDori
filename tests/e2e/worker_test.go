// Package e2e exercises the built executable through its public interfaces.
// The foreground hub and detached workers are independent OS processes.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/gitops"
	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
	"github.com/happyaspic-byte/CatDori/internal/redact"
)

type service struct {
	t                     *testing.T
	bin, home, api, token string
	cmd                   *exec.Cmd
	done                  chan error
	client                *http.Client
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func binary(t *testing.T) string {
	t.Helper()
	path := os.Getenv("CATDORI_BINARY")
	if path == "" || os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_BINARY and CATDORI_OMP_TEST=1 to exercise the compiled hub with real OMP")
	}
	path, err := filepath.Abs(path)
	must(t, err)
	_, err = os.Stat(path)
	must(t, err)
	return path
}

func temp(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	return dir
}

func launch(t *testing.T, bin string) *service {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	addr := l.Addr().String()
	must(t, l.Close())
	s := &service{t: t, bin: bin, home: filepath.Join(temp(t), "private hub"),
		api: "http://" + addr + "/api/v1/", client: &http.Client{
			Transport: &http.Transport{}, Timeout: 10 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}}
	s.cli("init", "--listen", addr)
	token, err := os.ReadFile(filepath.Join(s.home, "admin.token"))
	must(t, err)
	s.token = strings.TrimSpace(string(token))
	if s.token == "" {
		t.Fatal("empty admin token")
	}
	t.Cleanup(func() {
		s.client.CloseIdleConnections()
		if s.cmd != nil {
			_ = s.cmd.Process.Kill()
			<-s.done
		}
	})
	s.start()
	return s
}

func (s *service) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, s.bin, append([]string{"--home", s.home, "--json"}, args...)...)
	cmd.Dir = filepath.Dir(s.home)
	cmd.Env = omp.Environment(os.Environ())
	return cmd
}

func (s *service) cli(args ...string) []byte {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(s.t.Context(), 30*time.Second)
	defer cancel()
	b, err := s.command(ctx, args...).Output()
	if err != nil {
		s.t.Fatalf("catdori %s failed: %v", args[0], err)
	}
	if !json.Valid(b) {
		s.t.Fatalf("catdori %s returned invalid JSON", args[0])
	}
	return b
}

func (s *service) start() {
	s.t.Helper()
	cmd := s.command(s.t.Context(), "serve")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	must(s.t, cmd.Start())
	s.cmd = cmd
	done := make(chan error, 1)
	s.done = done
	go func() { done <- cmd.Wait() }()
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			s.cmd = nil
			line, _, _ := strings.Cut(stderr.String(), "\n")
			line = redact.Text(strings.ReplaceAll(line, s.token, "[redacted]"))
			s.t.Fatalf("hub exited during startup: %v %s", err, line[:min(1024, len(line))])
		default:
		}
		req, err := http.NewRequestWithContext(s.t.Context(), "GET", s.api+"health", nil)
		must(s.t, err)
		req.Header.Set("Authorization", "Bearer "+s.token)
		if res, err := s.client.Do(req); err == nil {
			var h struct{ Status string }
			err = json.NewDecoder(res.Body).Decode(&h)
			res.Body.Close()
			if err == nil && res.StatusCode == 200 && h.Status == "ok" {
				return
			}
		}
		time.Sleep(60 * time.Millisecond)
	}
	s.t.Fatal("timed out waiting for authenticated hub readiness")
}

// Kill only the foreground process. The worker can retain an outstanding
// interactive request while the hub's own storage is reopened.
func (s *service) crash() {
	s.t.Helper()
	must(s.t, s.cmd.Process.Kill())
	if err := <-s.done; err == nil {
		s.t.Fatal("expected an abnormal hub exit")
	}
	s.cmd = nil
	s.client.CloseIdleConnections()
}

func (s *service) shutdown() {
	s.t.Helper()
	s.call("POST", "shutdown", nil, nil, "")
	select {
	case err := <-s.done:
		s.cmd = nil
		must(s.t, err)
	case <-time.After(25 * time.Second):
		s.t.Fatal("hub did not stop gracefully")
	}
}

func (s *service) call(method, path string, payload, dest any, key string) {
	s.t.Helper()
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		must(s.t, err)
	}
	req, err := http.NewRequestWithContext(s.t.Context(), method, s.api+path, bytes.NewReader(body))
	must(s.t, err)
	req.Header.Set("Authorization", "Bearer "+s.token)
	req.Header.Set("X-CatDori", "1")
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	res, err := s.client.Do(req)
	must(s.t, err)
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	must(s.t, err)
	if bytes.Contains(data, []byte(s.token)) {
		s.t.Fatalf("%s leaked a credential", path)
	}
	if res.StatusCode != http.StatusOK {
		var p struct{ Error string }
		_ = json.Unmarshal(data, &p)
		s.t.Fatalf("%s %s: %d %s", method, path, res.StatusCode, p.Error)
	}
	if dest != nil {
		must(s.t, json.Unmarshal(data, dest))
	}
}

func (s *service) await(desc string, ready func(hub.Snapshot) bool) hub.Snapshot {
	s.t.Helper()
	deadline := time.Now().Add(180 * time.Second)
	var last hub.Snapshot
	for time.Now().Before(deadline) {
		var current hub.Snapshot
		s.call("GET", "snapshot", nil, &current, "")
		if ready(current) {
			return current
		}
		for _, task := range current.Tasks {
			if task.Status == hub.Failed {
				s.t.Fatalf("waiting for %s: task %s failed: %s", desc, task.ID, task.Reason)
			}
		}
		last = current
		select {
		case <-s.t.Context().Done():
			s.t.Fatal("test ended before " + desc)
		case <-time.After(300 * time.Millisecond):
		}
	}
	for _, task := range last.Tasks {
		s.t.Logf("task %s %s %s", task.ID, task.Status, task.Reason)
	}
	for _, w := range last.Workers {
		s.t.Logf("worker %s %s OMP %s %s", w.ID, w.Status, w.OMPVersion, w.Error)
	}
	s.t.Fatalf("timeout waiting for %s", desc)
	return last
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = omp.Environment(os.Environ())
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v", args[0], err)
	}
	return strings.TrimSpace(string(b))
}

func hasEvent(s hub.Snapshot, id, event string) bool {
	for _, l := range s.Logs {
		if l.Event == event && l.TaskID == id {
			return true
		}
	}
	return false
}

func request(projectID, kind, prompt string) hub.Input {
	return hub.Input{ProjectID: projectID, Prompt: prompt, Workflow: "none", Kind: kind, Model: omptest.Model, Thinking: "off", Priority: 50}
}

func TestCompiledHubCrashDuringApproval(t *testing.T) {
	bin := binary(t)
	var handoff, isolated atomic.Bool
	exact := regexp.MustCompile(`CATDORI_APPROVE ([a-f0-9]{40})`)
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		data, _ := json.Marshal(r.Messages)
		switch r.Number {
		case 1:
			return omptest.Reply{Text: "planner-handoff"}
		case 2:
			handoff.Store(bytes.Contains(data, []byte("planner-handoff")))
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": "proof.txt", "content": "catdori-proof\n"}}
		case 3:
			return omptest.Reply{Text: "writer-report"}
		case 4:
			// A simulated verdict proves routing, isolation and SHA binding.
			// It does not establish the quality of a live model's review.
			match := exact.FindSubmatch(data)
			if len(match) == 2 && bytes.Contains(data, []byte("+catdori-proof")) &&
				!bytes.Contains(data, []byte("writer-report")) && !bytes.Contains(data, []byte("planner-handoff")) {
				isolated.Store(true)
				return omptest.Reply{Text: "CATDORI_APPROVE " + string(match[1])}
			}
		}
		return omptest.Reply{Text: "CATDORI_REJECT"}
	})
	dir := temp(t)
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "CatDori tests")
	git(t, dir, "config", "user.email", "tests@example.invalid")
	git(t, dir, "commit", "--allow-empty", "--no-gpg-sign", "-qm", "seed")
	base := git(t, dir, "rev-parse", "HEAD")
	s := launch(t, bin)
	s.call("PATCH", "settings", map[string]any{
		"approval_mode": "always-ask", "timeout_sec": 120,
		"roles": map[string]any{"reviewer": map[string]string{"model": omptest.Model, "thinking": "off"}},
	}, nil, "")
	var p hub.Project
	s.call("POST", "projects", map[string]any{
		"name": "approval", "path": dir, "worktree": true, "base": "main",
		"test": []string{"git", "grep", "-q", "^catdori-proof$", "--", "proof.txt"},
	}, &p, "")
	input := request(p.ID, "development", "Write proof.txt with one line of requested evidence.")
	input.AgentCount = 2 // planner, writer; worktree policy adds the reviewer
	var task hub.Task
	s.call("POST", "tasks", input, &task, "restart-proof")
	var dialog string
	s.await("the worker's approval request", func(state hub.Snapshot) bool {
		for _, d := range state.Approvals {
			if d.TaskID == task.ID && d.Status == "pending" && d.Kind == "approval" {
				dialog = d.ID
				return true
			}
		}
		return false
	})
	if provider.Count() != 2 || !handoff.Load() {
		t.Fatalf("unexpected planner or writer calls: %d", provider.Count())
	}
	s.crash()
	s.start()
	var replay hub.Task
	s.call("POST", "tasks", input, &replay, "restart-proof")
	if replay.ID != task.ID || replay.Status != hub.Waiting {
		t.Fatalf("task lost across restart: %s %s", replay.ID, replay.Status)
	}
	s.call("POST", "approvals/"+dialog+"/approve", nil, nil, "")
	final := s.await("commit, verification and independent review", func(state hub.Snapshot) bool {
		return len(state.Tasks) == 1 && state.Tasks[0].Status == hub.Completed
	})
	done := final.Tasks[0]
	if done.Attempts != 3 || done.Progress != 100 || done.Commit == base || done.Commit == "" ||
		provider.Count() != 4 || !isolated.Load() || len(final.Agents) != 3 || len(final.Sessions) != 3 {
		t.Fatalf("completion mismatch: attempts=%d, calls=%d, isolated=%v sessions=%d", done.Attempts, provider.Count(), isolated.Load(), len(final.Sessions))
	}
	if git(t, dir, "rev-parse", done.Branch) != done.Commit || git(t, dir, "show", done.Commit+":proof.txt") != "catdori-proof" ||
		git(t, dir, "rev-parse", "HEAD") != base || git(t, dir, "status", "--porcelain") != "" {
		t.Fatal("incorrect Git evidence or mutation of original checkout")
	}
	var evidence struct {
		Author, Reviewer string
		TestSHA          string `json:"test_sha"`
		ReviewSHA        string `json:"review_sha"`
		Test             *gitops.TestResult
	}
	s.call("GET", "tasks/"+task.ID+"/evidence", nil, &evidence, "")
	if evidence.TestSHA != done.Commit || evidence.ReviewSHA != done.Commit || evidence.Author == "" ||
		evidence.Reviewer == "" || evidence.Author == evidence.Reviewer || evidence.Test == nil || !evidence.Test.Passed ||
		evidence.Test.SHA != done.Commit || evidence.Test.CommandSHA256 == "" || evidence.Test.OutputSHA256 == "" ||
		!hasEvent(final, task.ID, "git.test") || !hasEvent(final, task.ID, "git.review") {
		t.Fatal("incomplete or stale review/test evidence")
	}
	var cli hub.Task
	must(t, json.Unmarshal(s.cli("task", "status", task.ID), &cli))
	if cli.Commit != done.Commit || cli.Status != hub.Completed || cli.ID != done.ID {
		t.Fatal("CLI disagrees with REST API")
	}
	var tokens int64
	for _, u := range final.Usage {
		if u.TaskID != task.ID || u.WorkerID != "local" || u.Model != omptest.Model {
			t.Fatal("incorrect usage attribution")
		}
		tokens += u.Input + u.Output
	}
	if tokens != 60 {
		t.Fatalf("expected 4 x 15 simulated tokens, got %d", tokens)
	}
	s.shutdown()
	t.Logf("survived hub kill with pending approval; 3 sessions, %d provider calls, %d tokens, tested and reviewed SHA %s", provider.Count(), tokens, done.Commit)
}

// Pause and cancel are asynchronous. A new dispatch is safe only once the
// worker has durably closed the old attempt. Wait for the session receipt.
func TestCompiledPauseResumeCancel(t *testing.T) {
	bin := binary(t)
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		switch r.Number {
		case 1, 3:
			return omptest.Reply{Text: "too late", Delay: 40 * time.Second}
		case 2:
			return omptest.Reply{Text: "resumed once"}
		}
		return omptest.Reply{Text: "unexpected retry"}
	})
	s := launch(t, bin)
	var p hub.Project
	s.call("POST", "projects", map[string]any{"name": "lifecycle", "path": temp(t)}, &p, "")
	for i, action := range []string{"pause", "cancel"} {
		var task hub.Task
		s.call("POST", "tasks", request(p.ID, "question", "Wait for the first request."), &task, "")
		s.await("a live model request", func(state hub.Snapshot) bool {
			return provider.Count() == int64(1+2*i)
		})
		s.call("POST", "tasks/"+task.ID+"/"+action, nil, nil, "")
		want := hub.Paused
		if action == "cancel" {
			want = hub.Canceled
		}
		var sessionID string
		receipt := s.await(fmt.Sprintf("%s receipt", action), func(state hub.Snapshot) bool {
			for _, session := range state.Sessions {
				if session.TaskID == task.ID && session.Status == want {
					sessionID = session.ID
					return true
				}
			}
			return false
		})
		// The local model has accepted the request but has sent no usage.
		// Its cost must stay unknown across the pause and cancellation.
		missing := 0
		for _, u := range receipt.Usage {
			if u.TaskID == task.ID && u.SessionID == sessionID && !u.CostKnown && u.TokensMissing && u.Cost == 0 {
				missing++
			}
		}
		if missing != 1 || receipt.Tasks[0].CostKnown {
			t.Fatalf("%s with no usage reply: missing records=%d cost known=%v", action, missing, receipt.Tasks[0].CostKnown)
		}
		if action == "pause" {
			s.call("POST", "tasks/"+task.ID+"/resume", nil, nil, "")
			end := s.await("resumed task", func(state hub.Snapshot) bool {
				return len(state.Tasks) == 1 && state.Tasks[0].Status == hub.Completed
			})
			if end.Tasks[0].Attempts != 2 || end.Tasks[0].Result != "resumed once" || len(end.Sessions) != 1 || end.Sessions[0].ID != sessionID {
				t.Fatal("resume did not use the original logical session")
			}
		}
	}
	if provider.Count() != 3 {
		t.Fatalf("unexpected provider calls after cancel: %d", provider.Count())
	}
	s.shutdown()
}
