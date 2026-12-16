package routing

import (
	"math"
	"time"
)

// Host guard. MiB left for the OS and for logs may not be consumed by an
// admission. Unknown telemetry keeps the worker out of rotation.
const (
	guardDiskMB = 256
	heavyDiskMB = 1024
)

func (w Worker) headroom() (mem, disk int64, valid bool) {
	if !w.Online || w.CPUs <= 0 || math.IsNaN(w.CPU) || w.CPU < 0 || w.CPU > 100 ||
		w.RAMMB <= 0 || w.FreeMB <= 0 || w.FreeMB > w.RAMMB || w.DiskFreeMB <= 0 ||
		w.ReservedMB < 0 || w.ReservedDiskMB < 0 || w.ReservedMB > w.FreeMB || w.ReservedDiskMB > w.DiskFreeMB ||
		w.Limit <= 0 || w.Active < 0 || w.Heavy < 0 || w.Heavy > w.Active || w.Weight < 0 {
		return 0, 0, false
	}
	mem = w.FreeMB - w.ReservedMB - max(128, w.RAMMB/10)
	disk = w.DiskFreeMB - w.ReservedDiskMB - guardDiskMB
	return mem, disk, mem > 0 && disk > 0
}

// HeavySlots returns the current *total* ceiling for concurrent heavy work.
// Recompute after each reservation. A falling ceiling only stops admissions,
// never interrupts a job. Running jobs already appear in host telemetry.
func HeavySlots(w Worker) int {
	mem, disk, ok := w.headroom()
	if !ok || w.CPU >= 85 {
		return 0
	}
	limit := min(w.Limit, max(1, w.CPUs/2))
	extra := min(mem/heavyMB, disk/heavyDiskMB)
	if w.Heavy >= limit || extra >= int64(limit-w.Heavy) {
		return limit
	}
	return w.Heavy + int(extra)
}

// Choose applies a strict capacity gate followed by weighted least-load
// selection. Older assignments win ties, then stable worker IDs, independent
// of the iteration order of a worker map.
func Choose(workers []Worker, need Need) (Worker, bool) {
	if need.MemoryMB < 0 || need.DiskMB < 0 {
		return Worker{}, false
	}
	var best Worker
	score := 0.0
	for _, w := range workers {
		mem, disk, ok := w.headroom()
		if !ok || w.ID == "" || w.Active >= w.Limit || w.CPU >= 95 ||
			mem < int64(need.MemoryMB) || disk < int64(need.DiskMB) ||
			need.Heavy && w.Heavy >= HeavySlots(w) {
			continue
		}
		// CPU pressure matters immediately. Free memory is a smaller signal,
		// so a very large RAM host cannot monopolize all light tasks.
		s := float64(max(w.Weight, 1)) * float64(w.Limit) / float64(w.Active+1) *
			(1 - w.CPU/100) * (0.5 + 0.5*float64(mem)/float64(w.RAMMB))
		if s > score || s == score && (w.LastAssigned.Before(best.LastAssigned) ||
			w.LastAssigned.Equal(best.LastAssigned) && w.ID < best.ID) {
			best, score = w, s
		}
	}
	return best, best.ID != ""
}

// Priority ranks larger numbers first. One point of waiting credit every
// five minutes eventually outranks a stream of newly submitted priority 100s.
func Priority(base int, queued, now time.Time) int {
	p := min(100, max(0, base))
	if queued.IsZero() || !now.After(queued) {
		return p
	}
	return p + int(now.Sub(queued)/(5*time.Minute))
}
