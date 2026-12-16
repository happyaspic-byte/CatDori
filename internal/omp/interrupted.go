package omp

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Read only a bounded tail of the worker's regular session file. Validate
// both its location and the native header before examining any entry.
func scanJournal(r Request, s State, limit int, fromStart bool, visit func(id, kind string, line []byte) bool) (complete bool) {
	if s.SessionID != sessionID(r.SessionID) ||
		filepath.Dir(s.SessionFile) != filepath.Clean(r.SessionDir) ||
		!strings.HasSuffix(s.SessionFile, "_"+s.SessionID+".jsonl") {
		return
	}
	root, err := os.OpenRoot(r.SessionDir)
	if err != nil {
		return
	}
	defer root.Close()
	name := filepath.Base(s.SessionFile)
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	file, err := root.Open(name)
	if err != nil {
		return
	}
	defer file.Close()
	st, err := file.Stat()
	if err != nil || !os.SameFile(info, st) {
		return
	}

	// Current OMP files may have a title record before the session header.
	var header struct{ Type, ID string }
	decoder := json.NewDecoder(io.LimitReader(file, 64<<10))
	if decoder.Decode(&header) != nil {
		return
	}
	if header.Type == "title" {
		header.ID = ""
		if decoder.Decode(&header) != nil {
			return
		}
	}
	if header.Type != "session" || header.ID != s.SessionID {
		return
	}

	start := max(int64(0), st.Size()-int64(limit))
	if fromStart && start != 0 {
		return false
	}
	rows := bufio.NewScanner(io.NewSectionReader(file, start, int64(limit)))
	rows.Buffer(make([]byte, 64<<10), limit)
	if start != 0 {
		// The section may start inside a record.
		rows.Scan()
	}
	for rows.Scan() {
		var row struct{ ID, Type string }
		if json.Unmarshal(rows.Bytes(), &row) != nil {
			return
		}
		if row.Type == "model_usage" && row.ID == "" {
			return false
		}
		if row.Type == "title" || row.Type == "session" || row.ID == "" {
			continue
		}
		if !visit(row.ID, row.Type, rows.Bytes()) {
			return
		}
	}
	return rows.Err() == nil
}

// For long conversations avoid asking OMP for every past message. The
// returned ID is just a hint. get_entries must confirm it before use.
func journalHint(r Request, s State) *string {
	var last *string
	scanJournal(r, s, 64<<10, false, func(id, kind string, _ []byte) bool {
		if len(id) <= 128 {
			last = &id
		}
		return true
	})
	return last
}

// OMP can generate a speculative summary without ever applying it. There
// is no compaction event in that case, even on a successful turn. Reconcile
// the journal after OMP exits and before comparing the statistics window.
func (t *turn) finishJournal(r Request, interrupted bool) error {
	if t.requestID == "" || t.journal == nil {
		return nil
	}
	before := len(t.charges)
	err := t.recoverCompaction(r)
	// Completed auxiliary calls cannot tell us the cost of an interrupted
	// foreground request. Already accounted, completed batches stay final.
	auxiliaryOnly := len(t.charges) > 0 && !t.mainMetered
	if err != nil || interrupted && (len(t.charges) > before || auxiliaryOnly) {
		t.journal.pending = true
	}
	return err
}

// Only consider model_usage rows past a confirmed position in this
// worker's private session. Never write to OMP history.
func (t *turn) recoverCompaction(r Request) error {
	c := t.journal
	if !c.valid {
		c.pending = true
		return nil
	}
	// A confirmed empty get_entries response starts at the header.
	// Do not accept a truncated tail in that case.
	fromStart := c.since == nil
	found := fromStart
	var failure error
	visit := func(id, kind string, line []byte) bool {
		if !found {
			found = id == *c.since
			return true
		}
		if kind != "model_usage" {
			return true
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(line, &fields) != nil {
			return false
		}
		if charge, ok := journalCharge(fields); !ok {
			c.pending = true
		} else if charge.Model != "" {
			failure = t.addJournalCharge(id, charge)
		}
		return failure == nil
	}
	// Most turns fit within the short tail. Expand only if the confirmed
	// position was further back. No rows were charged until we found it.
	var complete bool
	if !fromStart {
		complete = scanJournal(r, t.result.State, 64<<10, false, visit)
	}
	if fromStart || !found {
		complete = scanJournal(r, t.result.State, 8<<20, fromStart, visit)
	}
	if !found || !complete {
		c.pending = true
	}
	return failure
}
