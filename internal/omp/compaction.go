package omp

import (
	"context"
	"encoding/json"
	"errors"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
)

// Read-only sessions use --no-tools. OMP rejects every extension in that
// mode, including the observer. Compaction can discard a previous message
// from the statistics window, so totals alone cannot recover the new calls.
type compactionCursor struct {
	since   *string
	valid   bool
	pending bool
}

func (t *turn) beginJournal(ctx context.Context, r Request, state rpc.SessionState) {
	var cmd rpc.GetEntriesCommand
	if state.MessageCount > 0 {
		cmd.Since = journalHint(r, projectState(state))
	}
	entries, err := t.GetEntries(ctx, cmd)
	// A rewrite can invalidate the hint. A fresh baseline is safe only
	// before this turn has been submitted.
	if err != nil && cmd.Since != nil && ctx.Err() == nil {
		var e *rpc.CommandError
		if errors.As(err, &e) && e.Code == "unknown_since" {
			cmd.Since = nil
			entries, err = t.GetEntries(ctx, cmd)
		}
	}
	t.journal = journalTail(entries, err)
	if t.journal.valid && len(entries.Entries) == 0 {
		t.journal.since = cmd.Since
	}
}

// get_entries returns append order. LeafID may point to an earlier branch.
// Keep only the last physical ID and never log or forward the raw entries.
func journalTail(entries rpc.SessionEntries, err error) *compactionCursor {
	c := &compactionCursor{}
	if err != nil || entries.Entries == nil {
		return c
	}
	if n := len(entries.Entries); n != 0 {
		var id string
		if json.Unmarshal(entries.Entries[n-1]["id"], &id) != nil || id == "" {
			return c
		}
		c.since = &id
	}
	c.valid = true
	return c
}

// Read new charges before publishing the end notice. In particular a
// cancellation in that callback must not lose an already committed summary.
func (t *turn) trackCompaction(ctx context.Context, frame rpc.RpcServerFrameVariant) error {
	c := t.journal
	if c == nil {
		return nil
	}
	switch frame.(type) {
	case rpc.ManualCompactionStartEvent, rpc.AutoCompactionStartEvent:
		c.pending = true
	case rpc.ManualCompactionEndEvent, rpc.AutoCompactionEndEvent:
		c.pending = true
		if c.valid {
			return t.compactionUsage(t.GetEntries(ctx, rpc.GetEntriesCommand{Since: c.since}))
		}
	}
	return nil
}

func (t *turn) compactionUsage(entries rpc.SessionEntries, err error) error {
	c := t.journal
	if err != nil || entries.Entries == nil {
		// A removed cursor or a response beyond the RPC limit cannot
		// justify charging the entire session again.
		c.valid = false
		return nil
	}
	if len(entries.Entries) == 0 {
		c.pending = false
		return nil
	}
	next := journalTail(entries, nil)
	var first error
	for _, entry := range entries.Entries {
		charge, valid := journalCharge(entry)
		if !valid {
			next.valid = false
			continue
		}
		if charge.Model == "" {
			continue
		}
		if e := t.addUsage(charge.Model, "", charge.Usage); e != nil && first == nil {
			// Stop the callback, but preserve the rest of this RPC batch.
			first = e
			t.emit = nil
		}
	}
	next.pending = !next.valid
	t.journal = next
	return first
}

// Ignore ordinary messages and the second representation of a discarded
// assistant reply. An unreadable charge makes the total uncertain.
func journalCharge(entry map[string]json.RawMessage) (ModelUsage, bool) {
	var kind, purpose, provider, model string
	if json.Unmarshal(entry["type"], &kind) != nil || kind == "" {
		return ModelUsage{}, false
	}
	if kind != "model_usage" {
		return ModelUsage{}, true
	}
	if json.Unmarshal(entry["purpose"], &purpose) != nil || purpose == "" {
		return ModelUsage{}, false
	}
	if purpose == "discarded-turn" {
		return ModelUsage{}, true
	}
	var u rpc.Usage
	if json.Unmarshal(entry["provider"], &provider) != nil || provider == "" ||
		json.Unmarshal(entry["model"], &model) != nil || model == "" ||
		json.Unmarshal(entry["usage"], &u) != nil {
		return ModelUsage{}, false
	}
	return ModelUsage{Model: provider + "/" + model, Usage: usage(u)}, true
}
