package omp

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func ownSession(r Request, s State) bool {
	return s.SessionID == sessionID(r.SessionID) &&
		filepath.Dir(s.SessionFile) == filepath.Clean(r.SessionDir) &&
		strings.HasSuffix(s.SessionFile, "_"+s.SessionID+".jsonl")
}

func openRegular(root *os.Root, name string) (*os.File, os.FileInfo) {
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return nil, nil
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil
	}
	st, err := file.Stat()
	if err != nil || !os.SameFile(info, st) {
		file.Close()
		return nil, nil
	}
	return file, st
}

type journalHeader struct{ Type, ID, ParentSession, ForkTrigger string }

func sessionHeader(file *os.File) journalHeader {
	// Match OMP 19.7's 1 MiB prefix in session-header-id.ts, including
	// the optional title slot. Multi-root sessions can have large headers.
	var header journalHeader
	decoder := json.NewDecoder(io.NewSectionReader(file, 0, 1<<20))
	if decoder.Decode(&header) != nil {
		return journalHeader{}
	}
	if header.Type == "title" {
		header = journalHeader{}
		if decoder.Decode(&header) != nil {
			return journalHeader{}
		}
	}
	if header.Type != "session" {
		return journalHeader{}
	}
	return header
}

// Read only a bounded tail of the worker's regular session file. Validate
// both its location and the native header before examining any entry.
func scanJournal(r Request, s State, limit int, fromStart bool, visit func(id, kind string, line []byte) bool) bool {
	if !ownSession(r, s) {
		return false
	}
	root, err := os.OpenRoot(r.SessionDir)
	if err != nil {
		return false
	}
	defer root.Close()
	file, st := openRegular(root, filepath.Base(s.SessionFile))
	if file == nil {
		return false
	}
	defer file.Close()
	if sessionHeader(file).ID != s.SessionID {
		return false
	}
	start := max(int64(0), st.Size()-int64(limit))
	if fromStart && start != 0 {
		return false
	}
	return scanEntries(io.NewSectionReader(file, start, int64(limit)), limit, start != 0, visit)
}

func scanEntries(r io.Reader, limit int, skipFirst bool, visit func(id, kind string, line []byte) bool) (complete bool) {
	rows := bufio.NewScanner(r)
	rows.Buffer(make([]byte, 64<<10), limit)
	if skipFirst {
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
	err := errors.Join(t.recoverCompaction(r), t.settleChildren(r))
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
		failure = t.savedCharge(chargeKey{id: id}, line)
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

func (t *turn) savedCharge(key chargeKey, line []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(line, &fields) != nil {
		t.journal.pending = true
		return nil
	}
	charge, ok := journalCharge(fields)
	if !ok {
		t.journal.pending = true
		return nil
	}
	if charge.Model == "" {
		return nil
	}
	return t.addSessionCharge(key, charge)
}
