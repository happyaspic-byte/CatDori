package worker

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
)

// An optional installation may disappear after an upgrade. Base OMP
// discovery must still work, while explicit Superkit turns require proof.
func installedSuperkit(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && (st.IsDir() || st.Mode().IsRegular())
}

func sample(ctx context.Context, t Target) (HostInfo, error) {
	dir := t.StateDir
	if t.Root != "" {
		root, err := directory(t.Root)
		if err != nil {
			return HostInfo{}, err
		}
		dir = root
	}
	h := HostInfo{
		OS: runtime.GOOS, Arch: runtime.GOARCH, CPUs: runtime.NumCPU(),
		CPU: -1, Tools: map[string]string{ReviewCapability: "1"},
	}
	for _, name := range []string{
		"omp", "bun", "git", "gh", "ssh", "go", "node", "npm", "pnpm", "python3",
		"uv", "cargo", "rustc", "java", "make", "cmake", "gcc", "docker", "rg",
	} {
		exe := name
		if name == "omp" {
			exe = t.OMP
		}
		if path, err := exec.LookPath(exe); err == nil {
			h.Tools[name] = path
		}
	}
	if installedSuperkit(t.SuperkitPath) {
		h.Tools["superkit"] = t.SuperkitPath
	} else if t.SuperkitPath != "" {
		h.Warnings = append(h.Warnings, "optional Superkit path unavailable; using base OMP")
	}
	if total, avail, ok := disk(dir); ok {
		h.DiskMB, h.DiskFreeMB = int64(total>>20), int64(avail>>20)
		// Managed trees live on the state volume, which may differ from
		// the source project's volume. Report the more constrained one.
		if dir != t.StateDir {
			if total, avail, ok := disk(t.StateDir); !ok {
				h.DiskMB, h.DiskFreeMB = 0, 0
			} else if int64(avail>>20) < h.DiskFreeMB {
				h.DiskMB, h.DiskFreeMB = int64(total>>20), int64(avail>>20)
			}
		}
	}
	resources(ctx, &h)
	if ctx.Err() != nil {
		return HostInfo{}, ctx.Err()
	}
	if h.CPU < 0 || math.IsNaN(h.CPU) {
		h.CPU = -1
		h.Warnings = append(h.Warnings, "CPU utilization unavailable")
	} else {
		h.CPU = math.Round(min(100, h.CPU)*10) / 10
	}
	if h.RAMMB == 0 {
		h.Warnings = append(h.Warnings, "RAM availability unknown")
	}
	if h.DiskMB == 0 {
		h.Warnings = append(h.Warnings, "disk availability unknown")
	}
	return h, nil
}

func measureInterval(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(180 * time.Millisecond):
		return true
	}
}

func utilization(before, idleBefore, after, idleAfter uint64) float64 {
	if after <= before || idleAfter < idleBefore || idleAfter-idleBefore > after-before {
		return -1
	}
	return 100 * (1 - float64(idleAfter-idleBefore)/float64(after-before))
}
