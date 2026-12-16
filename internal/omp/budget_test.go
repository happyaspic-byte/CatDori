package omp

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

func TestTurnBudget(t *testing.T) {
	for _, amount := range []float64{math.SmallestNonzeroFloat64, 1e-18, .00002, .001, 1.2, 10000} {
		limit := costAllowance(amount)
		if limit <= 0 || limit > amount || limit < amount*(1-1.01e-6) ||
			(amount == .00002 && limit > math.Nextafter(amount, 0)) {
			t.Fatalf("amount %g produced an unsafe limit %g", amount, limit)
		}
	}
	const rows = `{"type":"message","id":"a","message":{"role":"assistant","usage":{"cost":{"total":0.25}}}}
{"type":"model_usage","id":"b","purpose":"compaction:soft","usage":{"cost":{"total":0.125}}}
{"type":"model_usage","id":"c","purpose":"discarded-turn","usage":{"cost":{"total":0.125}}}
{"type":"message","id":"d","message":{"role":"toolResult","toolName":"task","details":{"usage":{"cost":{"total":0.5}}}}}
{"type":"message","id":"e","message":{"role":"toolResult","toolName":"read","details":{"usage":{"cost":{"total":500}}}}}
{"type":"message","id":"f","message":{"role":"user","usage":{"cost":{"total":500}}}}
`
	for _, mode := range []string{"new", "resume", "absolute", "read-only", "changed-index", "missing-index", "changed-file", "different-file", "unknown", "missing", "wrong-header", "duplicate", "symlink", "malformed", "negative", "canceled", "rounding"} {
		t.Run(mode, func(t *testing.T) {
			r := Request{SessionDir: t.TempDir(), SessionID: "root", TurnBudget: .00002, RequireHistory: mode != "new", ReadOnly: mode == "read-only" || mode == "changed-file"}
			sid := sessionID(r.SessionID)
			path := filepath.Join(r.SessionDir, "time_"+sid+".jsonl")
			state := State{SessionFile: path, SessionID: sid}
			body := fmt.Sprintf("{\"type\":\"title\"}\n{\"type\":\"session\",\"id\":%q}\n%s", sid, rows)
			write := func(path, data string) {
				t.Helper()
				if err := os.WriteFile(path, []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "absolute":
				r.MaxCost = .8
			case "wrong-header":
				body = strings.Replace(body, sid, "unrelated", 1)
			case "duplicate":
				write(filepath.Join(r.SessionDir, "other_"+sid+".jsonl"), body)
			case "malformed":
				body += `{"type":`
			case "negative":
				body = strings.Replace(body, "0.25", "-1", 1)
			case "symlink":
				write(path+".other", body)
				if err := os.Symlink(path+".other", path); err != nil {
					if goruntime.GOOS == "windows" {
						t.Skip("symlinks unavailable")
					}
					t.Fatal(err)
				}
			case "unknown":
				body += `{"type":"message","id":"g","message":{"role":"assistant"}}`
			case "canceled":
				cancel()
			case "rounding":
				r.TurnBudget = math.Nextafter(.00002, 1)
			}
			if mode != "missing" && mode != "new" && mode != "symlink" {
				write(path, body)
			}
			seed, err := prepareCostLimit(ctx, &r)
			switch mode {
			case "wrong-header", "duplicate", "malformed", "negative", "symlink", "missing":
				if !errors.Is(err, errCostHistory) {
					t.Fatalf("unverified cost accepted: %v", err)
				}
				return
			case "canceled":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			spent := 1.0
			if mode == "new" {
				spent = 0
			}
			cap := spent + .00002
			if mode == "absolute" {
				cap = .8
			}
			if seed.spent != spent || r.MaxCost > cap || cap-r.MaxCost > 1.01e-12 {
				t.Fatalf("spent=%g cap=%.16g expected upper bound %.16g", seed.spent, r.MaxCost, cap)
			}
			reported := &spent
			mismatch := false
			switch mode {
			case "changed-file":
				write(path, strings.Replace(body, "0.25", "0.10", 1))
				mismatch = true
			case "changed-index":
				spent = .9
				mismatch = true
			case "missing-index":
				reported = nil
				mismatch = true
			case "different-file":
				state.SessionFile = path + ".other"
				mismatch = true
			case "read-only":
				reported = nil
			}
			err = seed.confirm(ctx, r, state, reported)
			if (err != nil) != mismatch {
				t.Fatalf("expected mismatch=%t, got %v", mismatch, err)
			}
		})
	}
}
