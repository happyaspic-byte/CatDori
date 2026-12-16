package worker

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func read(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

func value(input, key string) (int64, bool) {
	for line := range strings.SplitSeq(input, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 1 && fields[0] == key {
			v, err := strconv.ParseInt(fields[1], 10, 64)
			return v, err == nil && v >= 0
		}
	}
	return 0, false
}

func counters(stat string) (total, idle uint64, ok bool) {
	// /proc/stat includes guest time in user/nice already.
	first, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(first)
	if len(f) < 9 || f[0] != "cpu" {
		return 0, 0, false
	}
	for i := 1; i <= 8; i++ {
		n, err := strconv.ParseUint(f[i], 10, 64)
		if err != nil {
			return 0, 0, false
		}
		total += n
		if i == 4 || i == 5 {
			idle += n
		}
	}
	return total, idle, true
}

// Linux cgroup v2 quotas are hierarchical. A service slice may impose the
// effective CPU or memory ceiling even when the task's own cgroup says max.
func cgroups(mount, self string) []string {
	for line := range strings.SplitSeq(self, "\n") {
		if suffix, ok := strings.CutPrefix(line, "0::/"); ok {
			if suffix != "" && !filepath.IsLocal(suffix) {
				return []string{mount}
			}
			var names []string
			for path := filepath.Join(mount, suffix); ; path = filepath.Dir(path) {
				names = append(names, path)
				if path == mount {
					return names
				}
			}
		}
	}
	return nil
}

func quota(s string) float64 {
	fields := strings.Fields(s)
	if len(fields) != 2 {
		return 0
	}
	n, e1 := strconv.ParseInt(fields[0], 10, 64)
	period, e2 := strconv.ParseInt(fields[1], 10, 64)
	if e1 != nil || e2 != nil || n <= 0 || period <= 0 {
		return 0
	}
	return float64(n) / float64(period)
}

func resources(ctx context.Context, h *HostInfo) {
	groups := cgroups("/sys/fs/cgroup", read("/proc/self/cgroup"))
	cores := float64(h.CPUs)
	var cpuStat string
	for _, dir := range groups {
		if q := quota(read(filepath.Join(dir, "cpu.max"))); q > 0 && q <= cores {
			cores = q
			cpuStat = filepath.Join(dir, "cpu.stat")
		}
	}
	h.CPUs = max(1, int(math.Ceil(cores)))
	before, idleBefore, ok := counters(read("/proc/stat"))
	var cgBefore int64
	var first bool
	if cpuStat != "" {
		cgBefore, first = value(read(cpuStat), "usage_usec")
	}
	start := time.Now()
	if !measureInterval(ctx) {
		return
	}
	if after, idleAfter, valid := counters(read("/proc/stat")); ok && valid {
		h.CPU = utilization(before, idleBefore, after, idleAfter)
	}
	if first {
		if used, valid := value(read(cpuStat), "usage_usec"); valid && used >= cgBefore {
			fraction := float64(used-cgBefore) / (time.Since(start).Seconds() * 1e6 * cores)
			h.CPU = max(h.CPU, 100*fraction)
		}
	}
	mem := read("/proc/meminfo")
	total, ok := value(mem, "MemTotal:")
	avail, have := value(mem, "MemAvailable:")
	if !ok || !have || avail > total {
		return
	}
	h.RAMMB, h.FreeMB = total/1024, avail/1024
	for _, dir := range groups {
		limit, err := strconv.ParseInt(read(filepath.Join(dir, "memory.max")), 10, 64)
		if err != nil || limit < 0 {
			continue
		}
		used, err := strconv.ParseInt(read(filepath.Join(dir, "memory.current")), 10, 64)
		if err != nil || used < 0 {
			h.FreeMB, h.RAMMB = 0, 0
			return
		}
		h.RAMMB = min(h.RAMMB, limit>>20)
		h.FreeMB = min(h.FreeMB, max(0, limit-used)>>20)
	}
}
