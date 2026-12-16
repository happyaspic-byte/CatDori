package worker

import (
	"slices"
	"testing"
)

func TestLinuxResources(t *testing.T) {
	group := "/sys/fs/cgroup"
	levels := cgroups(group, "0::/service/jobs")
	if !slices.Equal(levels, []string{group + "/service/jobs", group + "/service", group}) {
		t.Fatal(levels)
	}
	if got := cgroups(group, "0::/../../host"); !slices.Equal(got, []string{group}) {
		t.Fatal("invalid cgroup path", got)
	}
	if quota("250000 100000") != 2.5 || quota("max 100000") != 0 || quota("100000 0") != 0 || quota("") != 0 {
		t.Fatal("invalid CPU ceiling")
	}
	total, idle, ok := counters("cpu  30 1 7 40 9 1 2 10 1 1\ncpu0 10")
	if total != 100 || idle != 49 || !ok || utilization(0, 0, total, idle) != 51 {
		t.Fatalf("bad sample total=%d idle=%d", total, idle)
	}
	if _, _, ok := counters("cpu ???"); ok || utilization(2, 1, 1, 0) >= 0 {
		t.Fatal("malformed CPU data interpreted as idle")
	}
	if avail, ok := value("MemTotal: 2000 kB\nMemAvailable: 1200 kB", "MemAvailable:"); !ok || avail != 1200 {
		t.Fatal(avail)
	}
	if _, ok := value("MemAvailable: -1 kB", "MemAvailable:"); ok {
		t.Fatal("negative memory accepted")
	}
}
