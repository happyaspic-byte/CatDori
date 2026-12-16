package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/happyaspic-byte/CatDori/internal/hub"
	"github.com/happyaspic-byte/CatDori/internal/omp/omptest"
)

func resident(t *testing.T, pid int) (kb, fd int) {
	t.Helper()
	path := fmt.Sprintf("/proc/%d/", pid)
	data, e := os.ReadFile(filepath.Join(path, "status"))
	must(t, e)
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "VmRSS:") {
			kb, e = strconv.Atoi(strings.Fields(line)[1])
			must(t, e)
		}
	}
	files, e := os.ReadDir(filepath.Join(path, "fd"))
	must(t, e)
	return kb, len(files)
}

// TestSoak keeps a real hub and loopback OMP model alive and periodically
// creates independent turns, pausing between them to observe idle behavior.
func TestSoak(t *testing.T) {
	raw := os.Getenv("CATDORI_SOAK")
	if raw == "" {
		t.Skip("set CATDORI_SOAK (e.g. 1h) and compiled OMP integration flags")
	}
	duration, e := time.ParseDuration(raw)
	must(t, e)
	if duration < time.Minute {
		t.Fatal("choose at least one minute")
	}
	provider := omptest.Start(t, func(r omptest.Request) omptest.Reply { return omptest.Reply{Text: "ok"} })
	s := launch(t, binary(t))
	var p hub.Project
	s.call("POST", "projects", map[string]string{"name": "soak", "path": temp(t)}, &p, "")
	start := time.Now()
	end := start.Add(duration)
	next := start
	var latency []time.Duration
	var peak, peakFD, turns int
	for time.Now().Before(end) {
		if !time.Now().Before(next) {
			turns++
			var job hub.Task
			input := request(p.ID, "question", fmt.Sprintf("Report ok for check %d.", turns))
			s.call("POST", "tasks", input, &job, fmt.Sprint(turns))
			s.await("soak turn", func(x hub.Snapshot) bool {
				return len(x.Tasks) == turns && x.Tasks[0].ID == job.ID && x.Tasks[0].Status == hub.Completed && x.Tasks[0].Result == "ok"
			})
			next = next.Add(2 * time.Minute)
			t.Logf("%s completed %d turn(s), %d samples", time.Since(start).Round(time.Second), turns, len(latency))
		}
		if provider.Count() != int64(turns) {
			t.Fatalf("unexpected inference at idle: %d calls for %d turns", provider.Count(), turns)
		}
		var x hub.Snapshot
		before := time.Now()
		s.call("GET", "snapshot", nil, &x, "")
		latency = append(latency, time.Since(before))
		if len(x.Usage) != turns || len(x.Agents) != turns || len(x.Sessions) != turns {
			t.Fatal("count drift during soak")
		}
		rss, fd := resident(t, s.cmd.Process.Pid)
		peak = max(peak, rss)
		peakFD = max(peakFD, fd)
		if peak > 300*1024 || peakFD > 128 {
			t.Fatalf("resource envelope exceeded rss=%d KiB files=%d", peak, peakFD)
		}
		select {
		case <-t.Context().Done():
			t.Fatal(t.Context().Err())
		case <-time.After(min(time.Second, time.Until(end))):
		}
	}
	s.shutdown()
	slices.Sort(latency)
	t.Logf("duration=%s completions=%d model_calls=%d snapshots=%d p50=%s p95=%s max=%s hub_peak_rss_kib=%d hub_peak_fds=%d",
		time.Since(start).Round(time.Second), turns, provider.Count(), len(latency), latency[len(latency)/2], latency[len(latency)*95/100], latency[len(latency)-1], peak, peakFD)
}
