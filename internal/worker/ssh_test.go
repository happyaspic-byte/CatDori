//go:build linux

package worker

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
	"github.com/happyaspic-byte/CatDori/internal/worker/workertest"
)

func newSSH(t *testing.T, local Target, agentDir string) (*workertest.SSH, Target) {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	return workertest.NewSSH(t, exe, local.Root, local.StateDir, agentDir), Target{Host: workertest.Host, Root: local.Root}
}

func TestSSHConcurrentFirstConnection(t *testing.T) {
	if os.Getenv("CATDORI_SSH_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1")
	}
	omptest.ReapHelpers(t)
	_, target := newSSH(t, local(t), "")
	type result struct {
		host HostInfo
		err  error
	}
	start := make(chan struct{})
	results := make(chan result, 16)
	for range cap(results) {
		go func() {
			<-start
			host, err := Probe(t.Context(), target)
			results <- result{host, err}
		}()
	}
	close(start)
	var identity string
	for range cap(results) {
		r := <-results
		if r.err != nil {
			t.Error(r.err)
			continue
		}
		if r.host.Identity == "" || (identity != "" && r.host.Identity != identity) {
			t.Error("simultaneous SSH logins reported inconsistent worker identities")
		}
		identity = r.host.Identity
	}
	if identity == "" || probe(t, target).Identity != identity {
		t.Fatal("worker identity did not survive all connections closing")
	}
}

func TestSSHDropAndReconcile(t *testing.T) {
	if os.Getenv("CATDORI_SSH_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1")
	}
	omptest.ReapHelpers(t)
	local := local(t)
	j := fixture(t, local)
	server, target := newSSH(t, local, "")
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	target = probe(t, target)
	// A changed host key must fail before acceptance.
	server.ChangeHostKey(true)
	if _, err := Probe(ctx, target); err == nil {
		t.Fatal("accepted an unexpected host key")
	}
	server.ChangeHostKey(false)
	// Complete the Start on the remote host but drop its response.
	server.DropNextReply()
	if _, err := Start(ctx, target, j); err == nil {
		t.Fatal("dropped reply looked successful")
	}
	server.Stop()
	if _, err := Poll(ctx, target, j.ID, 0); err == nil {
		t.Fatal("offline worker unexpectedly replied")
	}
	// The check continues while SSH is unavailable.
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(j.Test[2]); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	starts(t, j)
	server.Start()
	s, err := Start(ctx, target, j)
	must(t, err)
	if s.State != Running {
		t.Fatalf("unexpected reconnected state %q: %s", s.State, s.Error)
	}
	if err := Control(ctx, target, j.ID, omp.Control{Kind: "steer", ID: "late", Text: "progress"}); !errors.Is(err, ErrRejected) {
		t.Fatal("SSH verification accepted an OMP command", err)
	}
	releaseCheck(t, j)
	s = await(ctx, t, target, j, true)
	if s.State != Succeeded || s.Test == nil || !s.Test.Passed || s.Test.SHA != j.SHA {
		t.Fatalf("unexpected receipt %+v", s)
	}
	must(t, Ack(ctx, target, j.ID, s.Cursor))
	if err := Control(ctx, target, j.ID, omp.Control{Kind: "state"}); !errors.Is(err, ErrRejected) {
		t.Fatal("terminal SSH attempt accepted a new command", err)
	}
	starts(t, j)
	t.Log("OpenSSH pinned-host rejection, lost Start response, stopped sshd, continuation, reconnect and exactly one verification confirmed")
}

func TestSSHRejectedStartAfterLostReply(t *testing.T) {
	if os.Getenv("CATDORI_SSH_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1")
	}
	omptest.ReapHelpers(t)
	local := local(t)
	server, target := newSSH(t, local, "")
	target = probe(t, target)
	ctx := t.Context()
	j := Job{ID: token(), TaskID: "verify", Dir: "offline", Mode: "verify", SHA: strings.Repeat("1", 40), Test: []string{"git", "status"}}
	server.DropNextReply()
	if _, err := Start(ctx, target, j); err == nil || errors.Is(err, ErrRejected) {
		t.Fatalf("lost admission result was not ambiguous: %v", err)
	}
	must(t, os.Mkdir(filepath.Join(local.Root, j.Dir), 0700))
	s, err := Start(ctx, target, j)
	must(t, err)
	if s.State != Failed || s.Stage != "admission" || s.Error == "" || s.Test != nil {
		t.Fatalf("SSH replay did not recover the original rejection: %+v", s)
	}
	must(t, Ack(ctx, target, j.ID, s.Cursor))
}

func TestRealSSHOMP(t *testing.T) {
	if os.Getenv("CATDORI_SSH_TEST") != "1" || os.Getenv("CATDORI_OMP_TEST") != "1" {
		t.Skip("set CATDORI_SSH_TEST=1 CATDORI_OMP_TEST=1")
	}
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply {
		if r.Number == 1 {
			return omptest.Reply{Tool: "write", Args: map[string]any{"path": "proof.txt", "content": "approved\n"}}
		}
		return omptest.Reply{Text: "ok"}
	})
	local := local(t)
	_, target := newSSH(t, local, provider.AgentDir)
	host, err := Probe(t.Context(), target)
	must(t, err)
	program, err := exec.LookPath("omp")
	must(t, err)
	if host.Identity == "" || host.Tools["omp"] != program {
		t.Fatalf("worker resolved OMP %q, expected %q", host.Tools["omp"], program)
	}
	t.Logf("OpenSSH worker resolved %s", program)
	for _, name := range []string{"bun", "node"} {
		if path, err := exec.LookPath(name); err == nil {
			if host.Tools[name] != path {
				t.Fatalf("worker resolved %s %q, expected %q", name, host.Tools[name], path)
			}
			t.Logf("OpenSSH worker resolved %s at %s", name, path)
		}
	}
	target.Identity = host.Identity
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	caps, err := Inspect(ctx, target, ".")
	must(t, err)
	if !caps.Extension || caps.Protocol == 0 || provider.Count() != 0 {
		t.Fatal("OMP discovery invoked model or failed to negotiate")
	}
	if len(caps.Models) != 2 {
		t.Fatalf("expected exactly two SSH fixture models, discovered %d", len(caps.Models))
	}
	for _, id := range []string{omptest.Model, omptest.ReasoningModel} {
		if !slices.ContainsFunc(caps.Models, func(m omp.Model) bool { return m.Provider+"/"+m.ID == id }) {
			t.Fatalf("SSH fixture missing %s", id)
		}
	}
	j := Job{ID: token(), TaskID: "ssh", Dir: ".", Model: omptest.Model, Prompt: "Write the proof to this temporary directory.", ApprovalMode: "always-ask", TimeoutSec: 60}
	s, approvals := turn(t, ctx, target, j)
	if s.State != Succeeded || s.Result.Text != "ok" || approvals != 1 || provider.Count() != 2 {
		t.Fatalf("SSH OMP state=%s error=%q approvals=%d calls=%d", s.State, s.Error, approvals, provider.Count())
	}
	b, err := os.ReadFile(filepath.Join(local.Root, "proof.txt"))
	must(t, err)
	if strings.TrimSpace(string(b)) != "approved" {
		t.Fatal("missing remote worker edit")
	}
	must(t, Control(ctx, target, j.ID, omp.Control{Kind: "cancel"}))
	must(t, Ack(ctx, target, j.ID, s.Cursor))
	t.Logf("OpenSSH worker OMP %s RPC %d, approved write and %d tokens recorded", caps.Version, caps.Protocol, s.Result.Usage.Total)
}
