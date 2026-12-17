package omp

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/google/uuid"
)

//go:embed observer.ts
var observer string

var versionPattern = regexp.MustCompile(`^omp(?:/| v)([0-9]+)\.([0-9]+)\.([0-9]+)$`)

// ErrNoModel identifies a worker profile with no usable default model.
var ErrNoModel = errors.New("OMP has no default model. Run omp as the worker user and use /login or select a local model with /model")

// Keep provider details and paths in OMP's own logs. The same diagnostic
// applies to a notice during a turn and one sent only on shutdown.
var errSessionPersistence = errors.New("OMP could not persist the session. Inspect the worker history, workspace and provider usage before retrying")

const (
	versionLimit = 30 * time.Second
	startupLimit = 45*time.Second + rpc.DefaultTimeout
	// Keep the daemon from discovery available across a slow first launch.
	// This is an idle grace period, independent of the task deadline.
	daemonGrace = 2 * time.Minute
)

// OMP can exit with no ready frame if its profile or selector is invalid.
// Retain only matching prefixes of known diagnostics. Never expose raw
// stderr, which can contain provider configuration or private prompts.
type startupDiagnostics struct {
	match []byte
	err   error
}

func (d *startupDiagnostics) Write(data []byte) (int, error) {
	if d.err != nil {
		return len(data), nil
	}
	chunk := append(d.match, data...)
	d.match = nil
	for _, pattern := range []string{"No default model selected.", "No models available.", `Run "omp models" to see available models.`} {
		if bytes.Contains(chunk, []byte(pattern)) {
			d.err = ErrNoModel
			if strings.HasPrefix(pattern, "Run ") {
				d.err = errors.New("OMP model not found. Run omp models as the worker user and select an available provider/id")
			}
			break
		}
		for n := min(len(chunk), len(pattern)-1); n > len(d.match); n-- {
			if bytes.HasSuffix(chunk, []byte(pattern[:n])) {
				d.match = []byte(pattern[:n])
				break
			}
		}
	}
	return len(data), nil
}

func program(executable string) string {
	if executable == "" {
		return "omp"
	}
	return executable
}

// Version rejects unrelated binaries, older schema families and unverified
// major upgrades. Probe additionally verifies the wire and extension APIs.
func Version(ctx context.Context, executable string) (string, error) {
	// npm OMP loads Bun and its dependency graph even for --version.
	// Limit this step independently. The worker's 90s inspection deadline
	// also bounds the subsequent handshake and catalog reads.
	ctx, cancel := context.WithTimeout(ctx, versionLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, program(executable), "--version")
	cmd.Env = Environment(cmd.Environ())
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("OMP version: %w", ctx.Err())
		}
		return "", fmt.Errorf("OMP version (check PATH, Bun and executable): %w", err)
	}
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(string(out)))
	if m == nil {
		return "", errors.New("unexpected OMP --version output")
	}
	v := strings.Join(m[1:], ".")
	minor, err := strconv.Atoi(m[2])
	if m[1] != "19" || err != nil || minor < 7 {
		return v, fmt.Errorf("unsupported OMP %s, use %s", v, TestedVersion)
	}
	return v, nil
}

// Environment strips hub credentials from both worker turns and local probes.
// Preserve OMP profile variables and custom model keys used by models.yml.
func Environment(src []string) []string {
	dst := make([]string, 0, len(src))
	for _, kv := range src {
		name, _, _ := strings.Cut(kv, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "CATDORI_") || strings.HasPrefix(name, "TELEGRAM_") ||
			strings.HasPrefix(name, "SLACK_") || strings.HasPrefix(name, "DISCORD_") ||
			strings.HasPrefix(name, "GIT_") || name == "GITHUB_TOKEN" || name == "GH_TOKEN" ||
			name == "GH_ENTERPRISE_TOKEN" || name == "GITHUB_ENTERPRISE_TOKEN" {
			continue
		}
		dst = append(dst, kv)
	}
	return dst
}

// A probe usually runs just before the first turn. Reuse OMP's own
// daemon across that gap so concurrent npm cold starts don't contend
// with session lease acquisition. Keep an explicit operator override.
func rpcEnvironment(src []string) []string {
	env := Environment(src)
	const key = "OMP_DAEMON_IDLE_GRACE_MS"
	fallback := key + "=" + strconv.FormatInt(daemonGrace.Milliseconds(), 10)
	for i, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, key) {
			if value == "" {
				env[i] = fallback
			}
			return env
		}
	}
	return append(env, fallback)
}

func sessionID(id string) string {
	if parsed, err := uuid.Parse(id); err == nil && parsed.String() == id {
		return id
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, []byte("catdori-omp:"+id)).String()
}

type runtime struct {
	*rpc.Client
	pid          int
	scratch      string
	prefix       string
	superstack   bool
	journalStart string
	seed         costSeed
	maxCost      float64
	sessionCost  *float64
	done         chan struct{}
	waitErr      error
	kill         func()
}

// Use the SDK's NewClient transport with our own child instead of Start. EOF
// must give OMP time to commit the transcript. The normal SDK Start.Close
// sends SIGTERM immediately and does not return OMP's persistence exit code.
func launch(ctx context.Context, req Request, probe bool) (*runtime, error) {
	scratch, err := os.MkdirTemp("", "catdori-omp-*")
	if err != nil {
		return nil, err
	}
	p := &runtime{scratch: scratch, done: make(chan struct{})}
	if err = p.start(ctx, req, probe); err != nil {
		_ = os.RemoveAll(scratch)
		return nil, err
	}
	return p, nil
}

func (p *runtime) args(r Request, probe bool) ([]string, error) {
	args := []string{"--mode", "rpc-ui", "--no-title", "--no-pty"}
	if probe {
		args = append(args, "--no-session")
	} else if r.RequireHistory {
		// --session-id can silently create a new conversation under a lost UUID.
		// Native --resume must find it in the original session directory.
		args = append(args, "--resume", sessionID(r.SessionID), "--session-dir", r.SessionDir)
	} else {
		if err := os.MkdirAll(r.SessionDir, 0700); err != nil {
			return nil, err
		}
		args = append(args, "--session-id", sessionID(r.SessionID), "--session-dir", r.SessionDir)
	}
	if r.Model != "" {
		args = append(args, "--model", r.Model)
	}
	mode := r.ApprovalMode
	if mode == "" {
		mode = "write"
	}
	if r.ReadOnly {
		mode = "always-ask"
		args = append(args, "--no-tools", "--tools", "read,grep,glob", "--no-rules", "--no-skills", "--no-context-files", "--no-lsp")
	} else {
		// Use the native per-process policy. Explicit tool rules and genuine
		// requests for human input must still go through normal dialog handling.
		if r.AutoApprove && !probe {
			mode = "yolo"
		}
		if r.SuperkitPath != "" {
			if _, err := os.Stat(r.SuperkitPath); err != nil {
				return nil, fmt.Errorf("Superkit path: %w", err)
			}
			args = append(args, "--extension", r.SuperkitPath)
		}
		nonce := uuid.NewString()
		p.prefix = "catdori:" + nonce + ":"
		file := filepath.Join(p.scratch, "observer.ts")
		capUSD := strconv.FormatFloat(r.MaxCost, 'f', -1, 64)
		models, _ := json.Marshal(r.AllowedModels)
		code := strings.NewReplacer("__RUN_NONCE__", nonce, "__COST_LIMIT__", capUSD, "__PROJECT_MODELS__", string(models)).Replace(observer)
		if err := os.WriteFile(file, []byte(code), 0600); err != nil {
			return nil, err
		}
		args = append(args, "--extension", file)
	}
	args = append(args, "--approval-mode", mode)
	if r.MaxCost > 0 {
		args = append(args, "--max-cost", strconv.FormatFloat(r.MaxCost, 'f', -1, 64))
	}
	if limit := r.limitSettings(); limit != "" {
		config := filepath.Join(p.scratch, "limits.yml")
		if err := os.WriteFile(config, []byte(limit), 0600); err != nil {
			return nil, err
		}
		args = append(args, "--config", config)
	}
	return args, nil
}

func (p *runtime) start(ctx context.Context, r Request, probe bool) error {
	if r.MaxCost > 0 {
		r.MaxCost = costAllowance(r.MaxCost)
	}
	if !probe && r.TurnBudget > 0 {
		var err error
		p.seed, err = prepareCostLimit(ctx, &r)
		if err != nil {
			return err
		}
	}
	p.maxCost = r.MaxCost
	args, err := p.args(r, probe)
	if err != nil {
		return err
	}
	cmd := exec.Command(program(r.Executable), args...)
	cmd.Dir = r.Dir
	cmd.Env = rpcEnvironment(cmd.Environ())
	var diagnostic startupDiagnostics
	cmd.Stderr = &diagnostic
	cmd.WaitDelay = 2 * time.Second
	isolate(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	// Wait must never close stdout before the SDK has drained the last frames.
	stdout, output, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	cmd.Stdout = output
	started := make(chan error, 1)
	go func() {
		// Linux Pdeathsig is tied to the creating thread. Keep it alive
		// for the child's lifetime even if Go retires idle threads.
		if goruntime.GOOS == "linux" {
			goruntime.LockOSThread()
			defer goruntime.UnlockOSThread()
		}
		startErr := cmd.Start()
		started <- startErr
		if startErr == nil {
			p.waitErr = cmd.Wait()
		}
		close(p.done)
	}()
	err = <-started
	_ = output.Close()
	if err != nil {
		_ = stdout.Close()
		return err
	}
	p.pid = cmd.Process.Pid
	p.kill = sync.OnceFunc(func() {
		select {
		case <-p.done:
		default:
			killTree(cmd.Process)
		}
		_ = stdout.Close()
	})
	client, err := p.connect(ctx, stdout, stdin)
	if err != nil {
		p.kill()
		<-p.done
		if diagnostic.err != nil {
			return diagnostic.err
		}
		return err
	}
	p.Client = client
	return nil
}

func (p *runtime) connect(ctx context.Context, stdout io.Reader, stdin io.WriteCloser) (*rpc.Client, error) {
	// OMP announces ready before finishing extension startup. Allow for a
	// 45s cold start plus the SDK's negotiation timeout. The SDK still limits
	// negotiation independently and an earlier task or probe deadline wins.
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, startupLimit)
	defer cancel()
	stop := context.AfterFunc(ctx, p.kill)
	// NewClient closes its writer and waits for EOF on startup failure. An
	// unresponsive peer cannot hold the worker lease indefinitely.
	client, err := rpc.NewClient(ctx, stdout, stdin)
	if !stop() && err == nil {
		// Cancellation raced the last response. The shutdown callback owns
		// the pipes, so never return a client that it is about to kill.
		p.kill()
		_ = client.Close()
		for range client.Frames() {
		}
		err = ctx.Err()
	}
	if err == nil {
		return client, nil
	}
	if cause := ctx.Err(); cause != nil && !errors.Is(err, cause) {
		// Killing a blocked read can surface a pipe error instead.
		err = cause
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, fmt.Errorf("OMP RPC startup timed out after %s before task input (check worker load and extension startup): %w", time.Since(started).Round(time.Millisecond), err)
	}
	return nil, fmt.Errorf("OMP RPC startup (check profile, model, lease and extensions): %w", err)
}

func (p *runtime) close(abort bool) error {
	return p.shutdown(abort, nil)
}

func (p *runtime) shutdown(abort bool, collect func(rpc.RpcServerFrameVariant) error) error {
	defer os.RemoveAll(p.scratch)
	// Bound writes as well as reads. A peer that stops reading can block an
	// in-progress command even after its own context deadline.
	watchdog := time.AfterFunc(5*time.Second, p.kill)
	defer func() { watchdog.Stop(); p.kill() }()
	if abort && p.Err() == nil {
		deadline, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_, _ = p.AbortAndRestoreQueue(deadline)
		cancel()
	}
	err := p.Close()
	var storageErr, usageErr error
	for frame := range p.Frames() {
		if failureSource(frame.Value) == "session-persistence" {
			storageErr = errSessionPersistence
		}
		if collect != nil {
			// Still collect later valid measurements after a malformed one.
			if e := collect(frame.Value); e != nil && usageErr == nil {
				usageErr = e
			}
		}
	}
	<-p.done
	return errors.Join(err, storageErr, usageErr, p.waitErr)
}
