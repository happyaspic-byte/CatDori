package routing

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestFreshness(t *testing.T) {
	now := time.Unix(1_000_000, 0)
	longAgo := now.Add(-24 * time.Hour)
	minutes := func(n int) time.Time { return now.Add(-time.Duration(n) * time.Minute) }
	for _, tc := range []struct {
		name  string
		watch Watch
		want  Action
	}{
		{"just started", Watch{Started: now}, Healthy},
		{"fresh update", Watch{Started: longAgo, Progress: now}, Healthy},
		{"first nudge", Watch{Started: minutes(10), Heartbeat: now}, Nudge},
		{"no duplicate nudge", Watch{Started: longAgo, Progress: minutes(18), Heartbeat: now, Stage: 1}, Healthy},
		{"second nudge", Watch{Started: longAgo, Progress: minutes(25), Heartbeat: now, Stage: 1}, Nudge},
		{"second sent", Watch{Started: minutes(40), Heartbeat: now, Stage: 2}, Healthy},
		{"escalate idle", Watch{Started: minutes(50), Heartbeat: now, Stage: 2}, Escalate},
		{"long gap across restart", Watch{Started: longAgo, Heartbeat: now}, Escalate},
		{"only one escalation", Watch{Started: longAgo, Heartbeat: now, Stage: 3}, Healthy},
		{"missing heartbeat", Watch{Started: minutes(2)}, Dead},
		{"lost connection", Watch{Started: longAgo, Heartbeat: minutes(4), LongRunning: true}, Dead},
		{"running compiler", Watch{Started: longAgo, Heartbeat: now, LongRunning: true}, Healthy},
		{"waiting for approval", Watch{Started: longAgo, Waiting: true}, Healthy},
		{"clock skew", Watch{Started: minutes(-1), Progress: minutes(-2), Heartbeat: minutes(-4)}, Healthy},
		{"no timestamp", Watch{}, Healthy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Evaluate(now, tc.watch); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestRecoveryPolicy(t *testing.T) {
	for _, tc := range []struct {
		err      error
		class    string
		delay    time.Duration
		failover bool
	}{
		{nil, "", 0, false},
		{fmt.Errorf("stop: %w", context.Canceled), "canceled", 0, false},
		{fmt.Errorf("execution: %w", context.DeadlineExceeded), "timeout", 0, false},
		{errors.New("ambiguous execution after provider 503"), "uncertain", 0, false},
		{errors.New("test failed: HTTP 500"), "verification", 0, false},
		{errors.New("cost limit reached"), "budget", 0, false},
		{errors.New("429 insufficient_quota"), "budget", 0, false},
		{errors.New("HTTP 403 forbidden"), "authorization", 0, false},
		{errors.New("context_length_exceeded"), "context", 0, false},
		{errors.New("out of memory"), "capacity", 0, false},
		{errors.New("compilation failed on 429 files"), "unknown", 0, false},
		{errors.New("HTTP 429 (retry-after: 180)"), "rate_limit", 180 * time.Second, true},
		{errors.New("HTTP 429 retry_after: 120s"), "rate_limit", 120 * time.Second, true},
		{errors.New("HTTP 429 Retry-After: 2m30s, then continue"), "rate_limit", 150 * time.Second, true},
		{errors.New("HTTP 429 Retry-After: 25h"), "rate_limit", 0, false},
		{errors.New("HTTP 429 Retry-After: invalid"), "rate_limit", 0, false},
		{errors.New("rate limit exceeded"), "rate_limit", 30 * time.Second, true},
		{errors.New("provider: 503"), "provider", 10 * time.Second, true},
		{errors.New("model_not_available"), "provider", 10 * time.Second, true},
		{errors.New("dial tcp: connection refused"), "connection", 5 * time.Second, false},
		{errors.New("rate limit retry-after: 99999999999999999"), "rate_limit", 0, false},
	} {
		got := Classify(tc.err, 0, 2)
		if got.Class != tc.class || got.Retry != (tc.delay > 0) || got.Delay != tc.delay || got.Failover != tc.failover {
			t.Errorf("%v: %+v", tc.err, got)
		}
	}
	e := errors.New("HTTP 503 Service unavailable")
	if f := Classify(e, 1, 3); !f.Retry || f.Delay != 20*time.Second {
		t.Fatal("backoff not exponential", f)
	}
	for _, n := range []int{-1, 2, 4, 99} {
		if f := Classify(e, n, 2); f.Retry || f.Delay != 0 || f.Failover {
			t.Errorf("retry %d exceeds limit: %+v", n, f)
		}
	}
	if f := Classify(e, 5, 100); f.Retry {
		t.Fatal("hard cap ignored")
	}
}
