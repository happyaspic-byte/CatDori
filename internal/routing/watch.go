package routing

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Evaluate returns one action for the current observation. The caller advances
// Stage for each nudge, records escalation as stage 3, and resets on progress.
// A heartbeat alone must not turn into evidence of forward progress.
func Evaluate(now time.Time, w Watch) Action {
	if w.Waiting || w.Stage >= 3 {
		return Healthy
	}
	active := w.Started
	if w.Progress.After(active) {
		active = w.Progress
	}
	beat := active
	if w.Heartbeat.After(beat) {
		beat = w.Heartbeat
	}
	if !beat.IsZero() && now.Sub(beat) >= 2*time.Minute {
		return Dead
	}
	if w.LongRunning || active.IsZero() {
		return Healthy
	}
	delta := now.Sub(active)
	switch {
	case delta >= 50*time.Minute:
		return Escalate
	case w.Stage == 0 && delta >= 10*time.Minute, w.Stage == 1 && delta >= 25*time.Minute:
		return Nudge
	default:
		return Healthy
	}
}

var (
	rateCode   = regexp.MustCompile(`(^|\b(http|status|error|code|response|returned|provider)[: =]+)429\b`)
	busyCode   = regexp.MustCompile(`(^|\b(http|status|error|code|response|returned|provider)[: =]+)(500|502|503|504|529)\b`)
	authCode   = regexp.MustCompile(`(^|\b(http|status|error|code|response|returned|provider)[: =]+)(401|403)\b`)
	retryAfter = regexp.MustCompile(`\bretry[-_ ]after[: =]+([^[:space:];,)\]]+)`)
)

func contains(s string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

// Classify is for a terminal worker failure, never an ambiguous SSH result.
// Model failover is restricted to known provider-side availability problems.
// Unknown and permanent failures require operator action. Retried operations
// still need a durable receipt and a fresh attempt ID.
func Classify(err error, retries, maxRetries int) Failure {
	if err == nil {
		return Failure{}
	}
	s := strings.ToLower(strings.TrimSpace(err.Error()))
	var f Failure
	switch {
	case errors.Is(err, context.Canceled) || contains(s, "cancelled", "canceled", "aborted"):
		f.Class = "canceled"
	case contains(s, "ambiguous", "unconfirmed", "unknown outcome", "identity changed", "executor lost"):
		f.Class = "uncertain"
	case contains(s, "test failed", "tests failed", "failed checks", "verification failed", "review rejected", "workflow proof", "activation evidence", "merge conflict"):
		f.Class = "verification"
	case contains(s, "budget", "cost limit", "max-cost", "spend cap", "insufficient_quota", "insufficient credit", "billing"):
		f.Class = "budget"
	case authCode.MatchString(s) || contains(s, "forbidden", "permission denied", "unauthorized", "authentication", "invalid api key", "invalid_api_key", "access denied"):
		f.Class = "authorization"
	case contains(s, "out of memory", "disk full", "no space left", "resource exhausted", "cannot allocate memory"):
		f.Class = "capacity"
	case contains(s, "context length", "context window", "context_length_exceeded", "too many tokens"):
		f.Class = "context"
	case rateCode.MatchString(s) || contains(s, "too many requests", "rate limit", "rate_limit", "rate-limit"):
		f.Class, f.Retry, f.Failover, f.Delay = "rate_limit", true, true, 30*time.Second
	case busyCode.MatchString(s) || contains(s, "temporarily unavailable", "service unavailable", "overloaded", "model unavailable", "model_not_available", "bad gateway"):
		f.Class, f.Retry, f.Failover, f.Delay = "provider", true, true, 10*time.Second
	case contains(s, "connection refused", "temporary failure in name resolution", "no such host", "network is unreachable", "dial tcp", "tls handshake timeout"):
		f.Class, f.Retry, f.Delay = "connection", true, 5*time.Second
	case errors.Is(err, context.DeadlineExceeded) || contains(s, "timeout", "timed out", "deadline exceeded"):
		f.Class = "timeout"
	default:
		f.Class = "unknown"
	}
	if !f.Retry || retries < 0 || retries >= min(maxRetries, 5) {
		return Failure{Class: f.Class}
	}
	f.Delay *= 1 << retries
	if m := retryAfter.FindStringSubmatch(s); m != nil {
		// Accept HTTP delay-seconds and provider durations such as 2m30s.
		// Do not retry sooner than an unparseable or excessive delay.
		seconds, err := strconv.ParseUint(m[1], 10, 32)
		delay := time.Duration(seconds) * time.Second
		if err != nil {
			delay, err = time.ParseDuration(m[1])
		}
		if err != nil || delay < 0 || delay > 24*time.Hour {
			return Failure{Class: f.Class}
		}
		f.Delay = max(f.Delay, delay)
	}
	return f
}
