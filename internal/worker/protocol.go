package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/omp"
)

// OpenSSH handles user/host authentication. The only remote command is a
// fixed literal. Job content, paths and all controls travel on stdin.
const (
	protocol = 1
	maxFrame = 16 << 20
)

type request struct {
	Version  int          `json:"version"`
	Op       string       `json:"op"`
	Root     string       `json:"root"`
	Identity string       `json:"identity,omitempty"`
	ID       string       `json:"id,omitempty"`
	After    int64        `json:"after,omitempty"`
	Dir      string       `json:"dir,omitempty"`
	Job      *Job         `json:"job,omitempty"`
	Control  *omp.Control `json:"control,omitempty"`
}

type response struct {
	Version int              `json:"version"`
	Error   string           `json:"error,omitempty"`
	Host    HostInfo         `json:"host,omitempty"`
	OMP     omp.Capabilities `json:"omp,omitempty"`
	Status  Snapshot         `json:"status,omitempty"`
}

// Probe performs a host-only sample without starting OMP or calling a model.
func Probe(ctx context.Context, target Target) (HostInfo, error) {
	r, err := call(ctx, target, request{Op: "probe"})
	return r.Host, err
}

// Inspect queries the actual OMP installation. Pass "." for a neutral directory.
func Inspect(ctx context.Context, target Target, dir string) (omp.Capabilities, error) {
	r, err := call(ctx, target, request{Op: "inspect", Dir: dir})
	return r.OMP, err
}

// Start records immutable ownership before starting a detached executor.
// Lost transport is not evidence of failure. Resend the identical request.
func Start(ctx context.Context, target Target, job Job) (Snapshot, error) {
	r, err := call(ctx, target, request{Op: "start", Job: &job, ID: job.ID})
	return r.Status, err
}

func Poll(ctx context.Context, target Target, id string, afterSeq int64) (Snapshot, error) {
	r, err := call(ctx, target, request{Op: "poll", ID: id, After: afterSeq})
	return r.Status, err
}

// Control durably enqueues an OMP inbox item or a cancellation (kind cancel).
// Supply the same ID for retransmission. For an answer use the dialog ID.
func Control(ctx context.Context, target Target, id string, c omp.Control) error {
	_, err := call(ctx, target, request{Op: "control", ID: id, Control: &c})
	return err
}

// Ack may be sent after the final receipt and all its events have been
// durably recorded by the hub. It enables delayed, idempotent log pruning.
func Ack(ctx context.Context, target Target, id string, cursor int64) error {
	_, err := call(ctx, target, request{Op: "ack", ID: id, After: cursor})
	return err
}

func call(ctx context.Context, t Target, q request) (response, error) {
	if err := Validate(t); err != nil {
		return response{}, fmt.Errorf("%w: %v", ErrRejected, err)
	}
	q.Version, q.Root, q.Identity = protocol, t.Root, t.Identity
	data, err := json.Marshal(q)
	if err != nil || len(data) > maxFrame {
		return response{}, fmt.Errorf("%w: invalid or oversized worker request", ErrRejected)
	}
	timeout := 25 * time.Second
	if q.Op == "inspect" {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if t.Host == "" {
		return handle(ctx, t, q)
	}
	// A host alias in the operator's ssh_config may choose the key and port.
	// No shell command, token, or user-controlled option is interpolated.
	cmd := exec.CommandContext(ctx, "ssh", "-T",
		"-oBatchMode=yes", "-oStrictHostKeyChecking=yes", "-oUpdateHostKeys=no",
		"-oClearAllForwardings=yes", "-oForwardAgent=no", "-oForwardX11=no",
		"-oPermitLocalCommand=no", "-oControlMaster=no", "-oControlPath=none",
		"-oConnectTimeout=8", "-oServerAliveInterval=5", "-oServerAliveCountMax=2",
		"--", t.Host, "catdori", "worker-agent")
	cmd.Stdin = bytes.NewReader(data)
	cmd.WaitDelay = 2 * time.Second
	var out boundedBuffer
	cmd.Stdout = &out
	// Never echo remote shell stderr or malformed output to the operator.
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return response{}, ctx.Err()
		}
		return response{}, fmt.Errorf("worker SSH call failed (check host keys, credentials and catdori on PATH): %w", err)
	}
	var r response
	if err := decode(out.buf.Bytes(), &r); err != nil || r.Version != protocol {
		return response{}, errors.New("invalid or incompatible worker response")
	}
	if r.Error != "" {
		if r.Error == errControlConflict.Error() {
			return response{}, errControlConflict
		}
		if rest, ok := strings.CutPrefix(r.Error, ErrRejected.Error()+": "); ok {
			return response{}, fmt.Errorf("%w: %s", ErrRejected, rest)
		}
		for _, known := range []error{ErrNotFound, ErrIdentity, ErrPruned, ErrConflict, ErrBusy} {
			if r.Error == known.Error() {
				return response{}, known
			}
		}
		return response{}, errors.New(r.Error)
	}
	if q.Op == "start" || q.Op == "poll" {
		if r.Status.ID != q.ID || r.Status.Identity == "" || (t.Identity != "" && t.Identity != r.Status.Identity) ||
			!(r.Status.Terminal() || r.Status.State == Queued || r.Status.State == Running) {
			return response{}, errors.New("unexpected attempt in worker response")
		}
	}
	if q.Op == "probe" && (r.Host.Identity == "" || (t.Identity != "" && t.Identity != r.Host.Identity)) {
		return response{}, ErrIdentity
	}
	return r, nil
}

// Keep an untrusted remote from exhausting hub memory, even on malformed SSH output.
type boundedBuffer struct{ buf bytes.Buffer }

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > maxFrame-b.buf.Len() {
		return 0, errors.New("worker response too large")
	}
	return b.buf.Write(p)
}

func decode(b []byte, v any) error {
	if len(b) > maxFrame {
		return errors.New("worker frame too large")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("trailing data in worker frame")
	}
	return nil
}

// Agent is the worker-agent subcommand. No service or TCP listener is needed.
// The SSH key can force "catdori worker-agent --root /srv/projects".
func Agent(args []string) error {
	var root string
	switch {
	case len(args) == 4 && args[0] == "--run":
		return execute(args[1], args[2], args[3])
	case len(args) == 2 && args[0] == "--root":
		root = args[1]
	case len(args) == 0:
		root = os.Getenv("CATDORI_WORKER_ROOT")
	default:
		return errors.New("usage: catdori worker-agent [--root <project-root>]")
	}
	return serve(os.Stdin, os.Stdout, root)
}

func serve(in io.Reader, out io.Writer, allowedRoot string) error {
	var q request
	body, err := io.ReadAll(io.LimitReader(in, maxFrame+1))
	if err != nil || decode(body, &q) != nil || q.Version != protocol {
		return errors.New("invalid or incompatible worker request")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	t := Target{Identity: q.Identity, Root: q.Root}
	var r response
	if err = validateRemoteRoot(t.Root); err == nil && allowedRoot != "" {
		// Resolve the configured root independently of project paths.
		// The login wrapper and the hub can use different aliases for it.
		t.Root, err = directory(t.Root)
		if err == nil {
			t.Root, err = projectPath(allowedRoot, t.Root)
		}
	}
	if err == nil {
		r, err = handle(ctx, t, q)
	}
	if err != nil {
		r = response{Error: err.Error()}
	}
	r.Version = protocol
	data, err := json.Marshal(r)
	if err != nil || len(data) > maxFrame {
		return errors.New("cannot encode worker response")
	}
	_, err = out.Write(data)
	return err
}
