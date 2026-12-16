package omp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// The SDK negotiates v2 only if the server advertises these frame limits.
func readyV2(enc *json.Encoder) error {
	return enc.Encode(map[string]any{
		"type": "ready", "protocolVersion": 1, "supportedProtocolVersions": []int{1, 2},
		"maxFrameBytes": 1048576, "maxReassembledFrameBytes": 67108864,
	})
}

// OMP advertises ready before extension startup completes. Use a virtual
// clock to exercise the real SDK without holding a test runner for minutes.
func delayedPeer(t *testing.T, in *io.PipeReader, out *io.PipeWriter, killed <-chan struct{}, ready, response time.Duration) {
	defer out.Close()
	defer in.Close()
	select {
	case <-killed:
		return
	case <-time.After(ready):
	}
	enc := json.NewEncoder(out)
	if err := readyV2(enc); err != nil {
		return
	}
	var cmd struct{ ID, Type string }
	if err := json.NewDecoder(in).Decode(&cmd); err != nil {
		return
	}
	if cmd.Type != "negotiate_protocol" {
		t.Errorf("unexpected command %q", cmd.Type)
		return
	}
	// An ordinary peer notices EOF on an SDK timeout.
	gone := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, in)
		close(gone)
	}()
	select {
	case <-gone:
		return
	case <-time.After(response):
	}
	_ = enc.Encode(map[string]any{
		"type": "response", "id": cmd.ID, "command": cmd.Type,
		"success": true, "data": map[string]int{"protocolVersion": 2},
	})
	<-gone
}

func TestRPCStartupBudget(t *testing.T) {
	const second = time.Second
	for _, tc := range []struct {
		name                             string
		ready, response, parent, elapsed time.Duration
		wantErr                          error
	}{
		{"slow ready then negotiation", 43 * second, 4 * second, 90 * second, 47 * second, nil},
		{"SDK negotiation deadline", 2 * second, 35 * second, 90 * second, 32 * second, context.DeadlineExceeded},
		{"no ready", 95 * second, 0, 100 * second, 75 * second, context.DeadlineExceeded},
		{"caller cuts negotiation short", 14 * second, 5 * second, 15 * second, 15 * second, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), tc.parent)
				defer cancel()
				in, stdin := io.Pipe()
				stdout, out := io.Pipe()
				killed := make(chan struct{})
				p := &runtime{kill: sync.OnceFunc(func() {
					close(killed)
					_ = in.Close()
					_ = out.Close()
				})}
				defer p.kill()
				go delayedPeer(t, in, out, killed, tc.ready, tc.response)
				start := time.Now()
				client, err := p.connect(ctx, stdout, stdin)
				elapsed := time.Since(start)
				if client != nil {
					_ = client.Close()
					for range client.Frames() {
					}
				}
				if !errors.Is(err, tc.wantErr) || elapsed != tc.elapsed {
					t.Fatalf("elapsed %s, err %v; want %s, %v", elapsed, err, tc.elapsed, tc.wantErr)
				}
				if err == nil {
					if client.ProtocolVersion() != 2 {
						t.Fatal("failed to negotiate RPC v2")
					}
				} else if !strings.Contains(err.Error(), "before task input") {
					t.Fatal("missing operator diagnostic", err)
				}
			})
		})
	}
}

func TestRPCStartupCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		in, stdin := io.Pipe()
		stdout, out := io.Pipe()
		// The peer announces ready, then never reads commands or closes stdout.
		go func() { _ = readyV2(json.NewEncoder(out)) }()
		p := &runtime{kill: sync.OnceFunc(func() {
			_ = in.Close()
			_ = out.Close()
		})}
		start := time.Now()
		time.AfterFunc(3*time.Second, cancel)
		client, err := p.connect(ctx, stdout, stdin)
		if client != nil || !errors.Is(err, context.Canceled) || time.Since(start) != 3*time.Second {
			t.Fatalf("cancellation after %s, client returned %t, err %v", time.Since(start), client != nil, err)
		}
	})
}

// OMP can report the storage error only when its stdin closes, after a
// retryable provider error has already ended the event loop.
func TestSessionPersistenceOnShutdown(t *testing.T) {
	in, stdin := io.Pipe()
	stdout, out := io.Pipe()
	p := &runtime{done: make(chan struct{}), kill: func() {
		_ = in.Close()
		_ = out.Close()
	}}
	defer p.kill()
	go func() {
		defer close(p.done)
		defer out.Close()
		defer in.Close()
		enc := json.NewEncoder(out)
		if err := readyV2(enc); err != nil {
			return
		}
		var cmd struct{ ID, Type string }
		if err := json.NewDecoder(in).Decode(&cmd); err != nil {
			return
		}
		if cmd.Type != "negotiate_protocol" {
			t.Errorf("unexpected command %q", cmd.Type)
			return
		}
		if err := enc.Encode(map[string]any{
			"type": "response", "id": cmd.ID, "command": cmd.Type,
			"success": true, "data": map[string]int{"protocolVersion": 2},
		}); err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, in)
		_ = enc.Encode(map[string]string{
			"type": "notice", "source": "session-persistence", "level": "error", "message": "private diagnostic",
		})
	}()
	var err error
	p.Client, err = p.connect(t.Context(), stdout, stdin)
	if err != nil {
		t.Fatal(err)
	}
	result := Result{Code: "http_503", Retryable: true, Usage: Usage{Total: 15}}
	providerErr := errors.New("HTTP 503")
	err = result.finish(providerErr, p.close(false))
	if !errors.Is(err, errSessionPersistence) || !errors.Is(err, providerErr) || strings.Contains(err.Error(), "private") {
		t.Fatalf("shutdown diagnostic: %v", err)
	}
	if result.Code != SessionPersistenceCode || result.Retryable || result.Usage.Total != 15 {
		t.Fatalf("shutdown result: %+v", result)
	}
}

func TestSessionPersistenceAbnormalExit(t *testing.T) {
	providerErr := errors.New("HTTP 503")
	exitErr := errors.New("exit status 1")
	result := Result{Code: "http_503", Retryable: true, Usage: Usage{Total: 15}}
	err := result.finish(providerErr, exitErr)
	if !errors.Is(err, providerErr) || !errors.Is(err, exitErr) {
		t.Fatalf("lost provider or shutdown diagnostic: %v", err)
	}
	if result.Code != SessionShutdownCode || result.Retryable || result.Usage.Total != 15 {
		t.Fatalf("unsafe result on abnormal exit: %+v", result)
	}
	normal := Result{Code: "http_503", Retryable: true}
	if err := normal.finish(providerErr, nil); !errors.Is(err, providerErr) || normal.Code != "http_503" || !normal.Retryable {
		t.Fatalf("lost normal provider retry: %v, %+v", err, normal)
	}
}
