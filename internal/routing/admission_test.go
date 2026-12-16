package routing

import (
	"math"
	"testing"
	"time"
)

func sample(id string) Worker {
	return Worker{ID: id, Online: true, CPUs: 8, CPU: 20, Weight: 1, RAMMB: 16384, FreeMB: 12000, DiskFreeMB: 10000, Limit: 6}
}

func TestAdmissionGuard(t *testing.T) {
	need := Need{MemoryMB: 384, DiskMB: 128}
	for name, change := range map[string]func(*Worker){
		"missing ID":              func(w *Worker) { w.ID = "" },
		"offline":                 func(w *Worker) { w.Online = false },
		"no CPU sample":           func(w *Worker) { w.CPU = -1 },
		"nonfinite CPU":           func(w *Worker) { w.CPU = math.NaN() },
		"invalid CPU":             func(w *Worker) { w.CPU = 101 },
		"saturated CPU":           func(w *Worker) { w.CPU = 95 },
		"unknown cores":           func(w *Worker) { w.CPUs = 0 },
		"unknown memory":          func(w *Worker) { w.RAMMB = 0 },
		"unknown disk":            func(w *Worker) { w.DiskFreeMB = 0 },
		"memory guard":            func(w *Worker) { w.FreeMB = 1638 + 383 },
		"disk guard":              func(w *Worker) { w.DiskFreeMB = 256 + 127 },
		"nonsensical memory":      func(w *Worker) { w.FreeMB = w.RAMMB + 1 },
		"invalid weight":          func(w *Worker) { w.Weight = -1 },
		"invalid active":          func(w *Worker) { w.Active = -1 },
		"invalid heavy":           func(w *Worker) { w.Heavy = 1 },
		"invalid reserved memory": func(w *Worker) { w.ReservedMB = -1 },
		"invalid reserved disk":   func(w *Worker) { w.ReservedDiskMB = -1 },
		"mem pending":             func(w *Worker) { w.ReservedMB = w.FreeMB - 128 },
		"disk pending":            func(w *Worker) { w.ReservedDiskMB = w.DiskFreeMB - 60 },
		"mem overcommitted":       func(w *Worker) { w.ReservedMB = math.MaxInt64 },
		"disk overcommitted":      func(w *Worker) { w.ReservedDiskMB = math.MaxInt64 },
		"disabled sessions":       func(w *Worker) { w.Limit = 0 },
		"full sessions":           func(w *Worker) { w.Active = w.Limit },
	} {
		t.Run(name, func(t *testing.T) {
			w := sample("busy")
			w.Weight = 100
			change(&w)
			if _, ok := Choose([]Worker{w}, need); ok {
				t.Fatalf("admitted %+v", w)
			}
			if choice, ok := Choose([]Worker{w, sample("safe")}, need); !ok || choice.ID != "safe" {
				t.Fatalf("invalid fallback %+v", choice)
			}
		})
	}
	w := sample("exact")
	w.FreeMB = w.RAMMB/10 + int64(need.MemoryMB)
	w.DiskFreeMB = 256 + int64(need.DiskMB)
	if c, ok := Choose([]Worker{w}, need); !ok || c != w {
		t.Fatal("exact headroom rejected", c)
	}
	if _, ok := Choose([]Worker{w}, Need{MemoryMB: -1}); ok {
		t.Fatal("negative demand accepted")
	}
	if _, ok := Choose(nil, need); ok {
		t.Fatal("no workers")
	}
}

func TestHeavySlotsAfterReservations(t *testing.T) {
	w := sample("host")
	d := Need{Heavy: true, MemoryMB: heavyMB, DiskMB: heavyDiskMB}
	if got := HeavySlots(w); got != 4 {
		t.Fatalf("CPU limit %d", got)
	}
	w.FreeMB = w.RAMMB/10 + 2*heavyMB
	if got := HeavySlots(w); got != 2 {
		t.Fatalf("memory limit %d", got)
	}
	for i := 0; i < 2; i++ {
		if _, ok := Choose([]Worker{w}, d); !ok {
			t.Fatal("expected a free slot", w)
		}
		w.Active++
		w.Heavy++
		w.ReservedMB += heavyMB
		w.ReservedDiskMB += heavyDiskMB
	}
	if _, ok := Choose([]Worker{w}, d); ok {
		t.Fatal("overcommit during warmup")
	}
	w.FreeMB -= w.ReservedMB
	w.ReservedMB = 0
	if _, ok := Choose([]Worker{w}, d); ok {
		t.Fatal("overcommit after sample")
	}
	w.FreeMB += heavyMB
	if cap := HeavySlots(w); cap != 3 {
		t.Fatalf("restored capacity %d", cap)
	}
	w.DiskFreeMB = guardDiskMB + w.ReservedDiskMB + heavyDiskMB - 1
	if HeavySlots(w) != 2 {
		t.Fatal("disk headroom ignored")
	}
	w.DiskFreeMB = 12000
	w.CPU = 90
	if _, ok := Choose([]Worker{w}, d); ok {
		t.Fatal("new heavy job during CPU pressure")
	}
	if _, ok := Choose([]Worker{w}, Need{MemoryMB: 384, DiskMB: 128}); !ok {
		t.Fatal("light job unnecessarily refused")
	}
	w.CPU = 20
	w.CPUs = 1
	if got := HeavySlots(w); got != 1 {
		t.Fatalf("single CPU capacity %d", got)
	}
}

func TestWeightedDispatchAndAging(t *testing.T) {
	a, b := sample("a"), sample("b")
	choose := func(expected string) {
		t.Helper()
		for _, workers := range [][]Worker{{a, b}, {b, a}} {
			if w, ok := Choose(workers, Need{MemoryMB: 768, DiskMB: 512}); !ok || w.ID != expected {
				t.Fatalf("got %v want %s", w, expected)
			}
		}
	}
	choose("a")
	now := time.Unix(200000, 0)
	a.LastAssigned = now
	choose("b")
	a.Weight = 2
	choose("a")
	a.Active = 3
	choose("b")
	b.CPU = 80
	choose("a")
	if Priority(1, now.Add(-9*time.Hour), now) <= Priority(100, now, now) {
		t.Fatal("old low priority task can starve")
	}
	if Priority(40, now.Add(5*time.Minute), now) != 40 || Priority(99, time.Time{}, now) != 99 || Priority(100, now.Add(-10*time.Minute), now) != 102 {
		t.Fatal("invalid aging")
	}
}

func BenchmarkChoose(b *testing.B) {
	workers := make([]Worker, 100)
	for i := range workers {
		workers[i] = sample(string(rune('A' + i)))
		workers[i].CPU = float64(i)
	}
	need := Need{Heavy: true, MemoryMB: heavyMB, DiskMB: heavyDiskMB}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok := Choose(workers, need); !ok {
			b.Fatal("no usable worker")
		}
	}
}
