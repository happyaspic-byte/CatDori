package hub

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/happyaspic-byte/CatDori/internal/instance"
)

// Bind every executable project setting, including the test argv and merge
// policy, to the original task. Rename alone has no effect on execution.
func policyHash(p Project) string {
	p.Name = ""
	data, _ := json.Marshal(p)
	return instance.Digest(string(data))
}
func (q *transaction) checkPolicy(t Task, p Project) error {
	previous, ok := get[string](q, "policy", t.ID)
	if !ok || previous != policyHash(p) {
		return conflict("project policy changed; submit a new task and reverify")
	}
	return q.err
}

// Never implicitly project a local basename onto a different machine.
func projectDir(p Project, w node) string {
	if len(w.Projects) > 0 && !slices.Contains(w.Projects, p.ID) {
		return ""
	}
	if w.Host == "" {
		if filepath.IsAbs(p.Path) {
			return p.Path
		}
		return ""
	}
	if dir := p.Paths[w.ID]; dir != "" {
		return dir
	}
	if filepath.IsAbs(p.Path) {
		return ""
	}
	return p.Path
}
func overlaps(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a = strings.ToLower(filepath.Clean(a))
	b = strings.ToLower(filepath.Clean(b))
	for _, pair := range [][2]string{{a, b}, {b, a}} {
		if rel, err := filepath.Rel(pair[0], pair[1]); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}
func localPath(dir, home string) (string, error) {
	// A local path can be provisioned later. Resolve existing ancestors now.
	abs := filepath.Clean(dir)
	root := abs
	for {
		if _, err := os.Lstat(root); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return "", invalid("cannot inspect project path")
		}
		parent := filepath.Dir(root)
		if parent == root {
			return "", invalid("inaccessible project root")
		}
		root = parent
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", invalid("broken symlink in project path")
	}
	info, err := os.Stat(base)
	if err != nil || !info.IsDir() {
		return "", invalid("expected project directory")
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", invalid("invalid project path")
	}
	real := filepath.Join(base, rel)
	canonical, err := filepath.EvalSymlinks(home)
	if err != nil {
		return "", err
	}
	if overlaps(real, canonical) {
		return "", invalid("project overlaps private hub data")
	}
	return real, nil
}
func remotePath(s string) bool {
	return filepath.IsLocal(s) && path.Clean(s) != "." && !strings.ContainsAny(s, "\x00\\:") && path.Clean(s) == s
}
func checkDistinct(w node, projects []Project) error {
	for i, p := range projects {
		dir := projectDir(p, w)
		if dir == "" {
			continue
		}
		for _, other := range projects[:i] {
			if overlaps(dir, projectDir(other, w)) {
				return conflict("project directories overlap on worker " + w.Name)
			}
		}
	}
	return nil
}
