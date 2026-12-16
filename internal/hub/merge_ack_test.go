package hub

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/happyaspic-byte/CatDori/internal/worker"
)

// A valid merge response and its confirmation are distinct exchanges. A lost
// confirmation cannot erase the acknowledged SHA or authorize a second write.
type mergeConfirmation struct {
	*deliveryAPI
	drop, contradictory, observed bool
}

func (a *mergeConfirmation) RoundTrip(req *http.Request) (*http.Response, error) {
	if a.merged && !a.observed && req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/pulls/1") {
		a.observed = true
		if a.drop {
			return nil, io.ErrUnexpectedEOF
		}
	}
	response, err := a.deliveryAPI.RoundTrip(req)
	if err == nil && a.contradictory && req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/merge") {
		a.merge = strings.Repeat("9", 40)
	}
	return response, err
}

func TestMergeReceiptSurvivesConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name            string
		drop, different bool
	}{
		{"contradictory first observation", false, true},
		{"different after lost confirmation", true, true},
		{"matching after lost confirmation", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, task, f := deliveryReady(t, true)
			ack := f.merge
			api := &mergeConfirmation{deliveryAPI: f, drop: tc.drop, contradictory: tc.different}
			h.github.Transport = api
			check(t, h.syncPull(t.Context(), task.ID))
			f.pass = true
			check(t, h.syncPull(t.Context(), task.ID))
			if !api.observed || f.puts != 1 || !f.merged {
				t.Fatal("expected a confirmation after exactly one successful merge request")
			}
			check(t, h.Close())
			h2, err := New(t.Context(), h.home, h.config)
			check(t, err)
			defer h2.Close()
			h2.github = h.github
			h2.online(t)
			v, err := h2.query(t.Context(), admin, "tasks", task.ID, "evidence")
			check(t, err)
			if v.(evidence).MergeReceiptSHA != ack {
				t.Fatal("lost the successful merge reply across restart")
			}
			if !tc.drop {
				// The very first contradictory GET must remain decisive even if the
				// response changes back to the original SHA after restart.
				f.merge = ack
			}
			check(t, h2.syncPull(t.Context(), task.ID))
			runs := h2.take(t)
			if tc.different {
				current := h2.view(t).Tasks[0]
				if len(runs) != 0 || current.Status != Failed || f.puts != 1 || !strings.Contains(current.Reason, "contradicts") {
					t.Fatalf("conflicting merge receipt: status=%s reason=%q jobs=%d writes=%d", current.Status, current.Reason, len(runs), f.puts)
				}
				return
			}
			if len(runs) != 1 || runs[0].Job.Mode != "regression" || runs[0].Job.SHA != ack {
				t.Fatal("matching evidence did not unblock the correct regression")
			}
			h2.job(t, "regression", worker.Snapshot{SHA: ack, Test: proof(ack)})
			check(t, h2.syncPull(t.Context(), task.ID))
			h2.job(t, "cleanup", worker.Snapshot{SHA: f.head})
			if h2.view(t).Tasks[0].Status != Completed || f.puts != 1 {
				t.Fatal("matching evidence should complete without replay")
			}
		})
	}
}
