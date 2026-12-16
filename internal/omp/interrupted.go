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
func scanJournal(r Request, s State, limit int, visit func(id, kind string, line []byte) bool) {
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
		if row.Type == "title" || row.Type == "session" || row.ID == "" {
			continue
		}
		if !visit(row.ID, row.Type, rows.Bytes()) {
			return
		}
	}
}

// For long conversations avoid asking OMP for every past message. The
// returned ID is just a hint. get_entries must confirm it before use.
func journalHint(r Request, s State) *string {
	var last *string
	scanJournal(r, s, 64<<10, func(id, kind string, _ []byte) bool {
		if len(id) <= 128 {
			last = &id
		}
		return true
	})
	return last
}

// OMP serializes get_entries behind manual compaction. If cancellation
// stops that queue, an earlier summary can already be on disk. Only after
// the child exits, read completed model_usage rows past the last RPC cursor
// in this worker's private session. Never write history or assume a full bill.
func (t *turn) recoverCompaction(r Request) error {
	c := t.journal
	if !c.valid || c.since == nil {
		return nil
	}
	found := false
	var failure error
	scanJournal(r, t.result.State, 8<<20, func(id, kind string, line []byte) bool {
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
		if charge, ok := journalCharge(fields); ok && charge.Model != "" {
			failure = t.addUsage(charge.Model, "", charge.Usage)
		}
		return failure == nil
	})
	return failure
}
