package omp

import (
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	rpc "github.com/can1357/oh-my-pi/sdk/go/omp-rpc"
	"github.com/google/uuid"
)

// OMP reports child assistant replies as subagent events, but writes the
// cost of background calls only to each task's own session. Record append
// positions before submitting the prompt. A started event can arrive after
// the child has written records, and timestamps can go backwards.
type childJournals struct {
	main       string
	prior      map[string]chargeKey
	active     map[string]rpc.SubagentLifecycleStatus
	incomplete bool
}

const (
	maxChildFiles = 256
	childTail     = 8 << 20
)

func childBaseline(r Request, s State) *childJournals {
	c := &childJournals{main: s.SessionFile, active: make(map[string]rpc.SubagentLifecycleStatus)}
	if !ownSession(r, s) {
		return c
	}
	root, err := os.OpenRoot(r.SessionDir)
	if err != nil {
		return c
	}
	defer root.Close()
	dir := strings.TrimSuffix(filepath.Base(s.SessionFile), ".jsonl")
	prior := make(map[string]chargeKey)
	st, err := root.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		c.prior = prior
		return c
	}
	if err != nil || !st.IsDir() {
		return c
	}
	// Bound the inventory, including unrelated tool artifacts. A nil
	// inventory cannot prove that a file is new. Limit the directory
	// read itself even if a tool created a very large number of files.
	left := 4096
	dirs := []string{dir}
	for len(dirs) > 0 {
		dir, dirs = dirs[0], dirs[1:]
		entries, ok := boundedDirectory(root, dir, left)
		if !ok {
			return c
		}
		left -= len(entries)
		for _, entry := range entries {
			name := filepath.Join(dir, entry.Name())
			if entry.IsDir() {
				dirs = append(dirs, name)
			} else if strings.HasSuffix(name, ".jsonl") {
				if len(prior) >= maxChildFiles {
					return c
				}
				prior[name] = childCursor(root, name)
			}
		}
	}
	c.prior = prior
	return c
}

func boundedDirectory(root *os.Root, dir string, left int) ([]os.DirEntry, bool) {
	f, err := root.Open(dir)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	var entries []os.DirEntry
	for len(entries) <= left {
		batch, err := f.ReadDir(min(128, left+1-len(entries)))
		entries = append(entries, batch...)
		if err != nil {
			return entries, errors.Is(err, io.EOF) && len(entries) <= left
		}
	}
	return nil, false
}

// OMP may replace a resumed file during compaction. Its session UUID and
// last physical entry ID survive the replacement. Keep no transcript text.
func childCursor(root *os.Root, name string) chargeKey {
	file, info := openRegular(root, name)
	if file == nil {
		return chargeKey{}
	}
	defer file.Close()
	cursor := chargeKey{session: sessionHeader(file).ID}
	const limit = 64 << 10
	start := max(int64(0), info.Size()-limit)
	ok := scanEntries(io.NewSectionReader(file, start, limit), limit, start != 0, func(id, _ string, _ []byte) bool {
		cursor.id = id
		return true
	})
	if !ok || len(cursor.id) > 128 {
		return chargeKey{}
	}
	return cursor
}

// Register only native task lifecycle notifications, including those
// drained after cancellation. A second wake in one turn shares the cursor.
func (t *turn) followChild(p rpc.SubagentLifecyclePayload) {
	c := t.children
	if c == nil || t.requestID == "" {
		return
	}
	path := value(p.SessionFile)
	_, seen := c.active[path]
	if p.ID == "" || filepath.Base(path) != p.ID+".jsonl" || filepath.Clean(path) != path ||
		!strings.HasPrefix(path, strings.TrimSuffix(c.main, ".jsonl")+string(filepath.Separator)) ||
		(!seen && len(c.active) >= maxChildFiles) {
		c.incomplete = true
		return
	}
	c.active[path] = p.Status
}

// Validate every parent link back to this worker's session. The parent
// of a resumed task need not be running in this turn.
func openChild(root *os.Root, main, path string) (*os.File, os.FileInfo, string) {
	parent := main
	for {
		dir := strings.TrimSuffix(parent, ".jsonl")
		if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
			return nil, nil, ""
		}
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return nil, nil, ""
		}
		part, _, nested := strings.Cut(path[len(dir)+1:], string(filepath.Separator))
		current := filepath.Join(dir, part)
		if nested {
			current += ".jsonl"
		}
		file, st := openRegular(root, current)
		if file == nil {
			return nil, nil, ""
		}
		h := sessionHeader(file)
		sid, err := uuid.Parse(h.ID)
		if err != nil || sid == uuid.Nil || sid.String() != h.ID || h.ForkTrigger != "task" ||
			h.ParentSession != filepath.Join(root.Name(), parent) {
			file.Close()
			return nil, nil, ""
		}
		if !nested {
			return file, st, h.ID
		}
		file.Close()
		parent = current
	}
}

func (t *turn) settleChildren(r Request) error {
	c := t.children
	if c == nil {
		return nil
	}
	if c.incomplete {
		t.journal.pending = true
	}
	if len(c.active) == 0 {
		return nil
	}
	if c.prior == nil || t.result.State.SessionFile != c.main || !ownSession(r, t.result.State) {
		t.journal.pending = true
		return nil
	}
	root, err := os.OpenRoot(r.SessionDir)
	if err != nil {
		t.journal.pending = true
		return nil
	}
	defer root.Close()
	main := filepath.Base(c.main)
	parent, _ := openRegular(root, main)
	if parent == nil {
		t.journal.pending = true
		return nil
	}
	header := sessionHeader(parent)
	parent.Close()
	if header.ID != t.result.State.SessionID {
		t.journal.pending = true
		return nil
	}
	remaining := int64(32 << 20)
	var first error
	for _, path := range slices.Sorted(maps.Keys(c.active)) {
		complete, err := t.readChild(root, main, path, &remaining)
		if !complete || c.active[path] != rpc.SubagentLifecycleStatusCompleted {
			t.journal.pending = true
		}
		if first == nil {
			first = err
		}
	}
	return first
}

func (t *turn) readChild(root *os.Root, main, path string, remaining *int64) (bool, error) {
	local, err := filepath.Rel(root.Name(), path)
	if err != nil || !filepath.IsLocal(local) {
		return false, nil
	}
	file, info, sid := openChild(root, main, local)
	if file == nil {
		return false, nil
	}
	defer file.Close()
	prev, exists := t.children.prior[local]
	if sid == t.result.State.SessionID || (exists && (prev.session != sid || prev.id == "")) {
		return false, nil
	}
	n := min(*remaining, childTail, info.Size())
	start := info.Size() - n
	if n == 0 || (!exists && start != 0) {
		return false, nil
	}
	*remaining -= n
	found := !exists
	var failure error
	complete := scanEntries(io.NewSectionReader(file, start, n), childTail, start != 0, func(id, kind string, line []byte) bool {
		if !found {
			found = id == prev.id
		} else if kind == "model_usage" {
			failure = t.savedCharge(chargeKey{sid, id}, line)
		}
		return failure == nil
	})
	return found && complete, failure
}
