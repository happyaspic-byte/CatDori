//go:build linux

package workertest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// npm ci --ignore-scripts leaves a placeholder bun in the OMP bin
// directory. Conversely a separate Bun directory can ship its own omp.
func TestRuntimePathPreservesToolSelection(t *testing.T) {
	tools := func(names ...string) string {
		t.Helper()
		dir := t.TempDir()
		for _, name := range names {
			must(t, os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0700))
		}
		return dir
	}
	standalone, npm, platform := tools("omp"), tools("omp", "bun"), tools("bun")
	node, other := tools("node"), tools("unrelated")
	for _, tc := range []struct {
		name string
		path []string
	}{
		{"npm-pinned-bun", []string{other, platform, npm, node}},
		{"standalone-before-npm", []string{standalone, other, npm, node}},
		{"shared-bin", []string{npm, node, other, npm}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PATH", strings.Join(tc.path, ":"))
			want := map[string]string{}
			for _, tool := range []string{"omp", "bun", "node"} {
				path, err := exec.LookPath(tool)
				must(t, err)
				want[tool] = path
			}
			t.Setenv("PATH", runtimePath())
			if strings.Contains(os.Getenv("PATH"), other) {
				t.Fatal("unrelated caller directory was exposed")
			}
			for tool, path := range want {
				actual, err := exec.LookPath(tool)
				must(t, err)
				if actual != path {
					t.Errorf("%s resolved to %q, expected %q", tool, actual, path)
				}
			}
		})
	}
}
