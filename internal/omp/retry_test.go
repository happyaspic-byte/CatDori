package omp

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

// Fail through the chat transport's own retries so the OMP session has
// to schedule its next attempt with a jittered backoff.
func TestRealOMPAutomaticRetry(t *testing.T) {
	ctx, r := realOMP(t)
	r.AllowedModels = []string{r.Model}
	r.Thinking, r.AutoApprove = "persistent", true
	mock := omptest.Start(t, func(req omptest.Request) omptest.Reply {
		if req.Number <= 6 {
			return omptest.Reply{Status: 500}
		}
		return omptest.Reply{Text: "recovered"}
	})
	var notices []string
	res, err := Run(ctx, r, func(e Event) error {
		if e.Kind == "notice" && strings.HasPrefix(e.Text, "OMP retry ") {
			notices = append(notices, e.Text)
		}
		return nil
	}, nil)
	t.Logf("calls=%d retries=%v code=%s", mock.Count(), notices, res.Code)
	if err != nil || res.Text != "recovered" || mock.Count() != 7 || len(notices) != 1 {
		t.Fatalf("unexpected automatic retry result text=%q err=%v", res.Text, err)
	}
}

// Match the SDK's dispatch: known events that fail decoding retain their
// original bytes in UnknownNotification.
func retryFrame(raw string) rpc.RpcServerFrameVariant {
	var frame rpc.RpcServerFrame
	if err := json.Unmarshal([]byte(raw), &frame); err != nil {
		var header struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(raw), &header)
		return rpc.UnknownNotification{Type: header.Type, Raw: json.RawMessage(raw), Err: err}
	}
	return frame.Value
}

func TestAutoRetryStart(t *testing.T) {
	const body = `{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":421.125,"errorMessage":"private provider text","errorId":5}`
	for _, tc := range []struct{ delay, want string }{
		{"421.125", "422"}, {"0.1", "1"}, {"1.25e2", "125"}, {"0", "0"}, {"420", "420"},
	} {
		tr, events := collectingTurn()
		raw := strings.Replace(body, "421.125", tc.delay, 1)
		if err := tr.receive(retryFrame(raw)); err != nil {
			t.Errorf("delay %s: %v", tc.delay, err)
		} else if len(*events) != 1 || (*events)[0].Kind != "notice" || (*events)[0].Text != "OMP retry 1/3 in "+tc.want+" ms" {
			t.Errorf("delay %s: %#v", tc.delay, *events)
		}
	}
	tr, _ := collectingTurn()
	stopped := errors.New("storage stopped")
	tr.emit = func(Event) error { return stopped }
	if !errors.Is(tr.receive(retryFrame(body)), stopped) {
		t.Fatal("lost retry callback error")
	}
	for _, raw := range []string{
		strings.Replace(body, "421.125", `"421.125"`, 1),
		strings.Replace(body, "421.125", "null", 1),
		strings.Replace(body, "421.125", "-0.5", 1),
		strings.Replace(body, "421.125", "1e40", 1),
		strings.Replace(body, `"delayMs":421.125,`, "", 1),
		strings.Replace(body, `"attempt":1`, `"attempt":1.2`, 1),
		strings.Replace(body, "maxAttempts", "missing", 1),
		strings.Replace(body, "errorMessage", "missing", 1),
		strings.Replace(body, `"errorId":5`, `"errorId":"secret"`, 1),
		strings.Replace(body, "auto_retry_start", "auto_retry_end", 1),
		`{"type":"rpc_frame_error"}`,
	} {
		tr, events := collectingTurn()
		if err := tr.receive(retryFrame(raw)); err == nil || !strings.HasPrefix(err.Error(), "unsupported OMP RPC frame") || strings.Contains(err.Error(), "private") || len(*events) > 0 {
			t.Errorf("malformed %s: got %v, %#v", raw, err, *events)
		}
	}
}
