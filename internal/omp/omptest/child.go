package omptest

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ChildScenario controls the depth and the replies after delegation.
type ChildScenario struct {
	Depth       int
	BeforeTask  *Reply
	LeafReply   func() Reply
	ParentReply func(Request) Reply
}

// ChildSummaries delegates to a native OMP task. Only the leaf exceeds
// its compaction threshold, once on entry and once after the read tool.
// A test can interrupt the leaf while its final reply is still pending.
func ChildSummaries(t testing.TB, dir string, scenario ChildScenario) *Server {
	t.Helper()
	depth := scenario.Depth
	data := strings.Repeat(strings.Repeat("region ", 9)+"region\n", 1580)
	if err := os.WriteFile(filepath.Join(dir, "child.txt"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	delegate := func(name, prompt string) Reply {
		return Reply{Tool: "task", Args: map[string]any{
			"name": name, "agent": "task", "task": prompt, "solutionSpace": "none",
		}}
	}
	leaf := func() Reply {
		return delegate("leaf", "report leaf findings "+strings.Repeat("region ", 6500))
	}
	var delegated, read atomic.Bool
	var summaries atomic.Int64
	s := Start(t, func(q Request) Reply {
		taskRequest := int64(1)
		if scenario.BeforeTask != nil {
			if q.Number == 1 {
				return *scenario.BeforeTask
			}
			taskRequest++
		}
		if q.Number == taskRequest {
			if depth == 2 {
				return delegate("middle", "delegate intermediate work")
			}
			return leaf()
		}
		if q.Number > 16 {
			return Reply{Status: 400}
		}
		if len(q.Tools) == 0 {
			summaries.Add(1)
			return Reply{Text: "brief summary"}
		}
		for _, m := range q.Messages {
			if m.Role != "user" {
				continue
			}
			switch {
			case bytes.Contains(m.Content, []byte("report leaf findings")):
				if !read.Swap(true) {
					return Reply{Tool: "read", Args: map[string]any{"path": "child.txt"}}
				}
				if scenario.LeafReply != nil {
					return scenario.LeafReply()
				}
				return Reply{Text: "leaf response", Delay: 450 * time.Millisecond}
			case bytes.Contains(m.Content, []byte("delegate intermediate work")) && !delegated.Swap(true):
				return leaf()
			}
		}
		if scenario.ParentReply != nil {
			return scenario.ParentReply(q)
		}
		return Reply{Text: "brief response"}
	})
	WriteConfig(t, s.AgentDir, map[string]any{
		"compaction": map[string]any{"keepRecentTokens": 50, "methodOrder": []string{"soft"}, "thresholdTokens": 95000},
		"task":       map[string]any{"agentCompactionThresholdOverrides": map[string]any{"task": 25000}, "maxRecursionDepth": depth},
	})
	t.Cleanup(func() {
		if !read.Load() || summaries.Load() != 2 || delegated.Load() != (depth == 2) {
			t.Errorf("depth=%d delegated=%v read=%v summaries=%d", depth, delegated.Load(), read.Load(), summaries.Load())
		}
	})
	return s
}
