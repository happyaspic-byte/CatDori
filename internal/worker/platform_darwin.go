package worker

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func resources(ctx context.Context, h *HostInfo) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// macOS top reports an initial boot average. Only consume the second
	// sample. -n 0 prevents process details from entering the output.
	top := exec.CommandContext(ctx, "/usr/bin/top", "-l", "2", "-s", "1", "-n", "0")
	top.Env = []string{"LC_ALL=C"}
	if data, err := top.Output(); err == nil {
		var samples int
		for line := range strings.SplitSeq(string(data), "\n") {
			var user, sys, idle float64
			if n, _ := fmt.Sscanf(line, "CPU usage: %f%% user, %f%% sys, %f%% idle", &user, &sys, &idle); n == 3 {
				samples++
				if samples == 2 {
					h.CPU = user + sys
				}
			}
		}
	}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return
	}
	cmd := exec.CommandContext(ctx, "/usr/bin/vm_stat")
	cmd.Env = []string{"LC_ALL=C"}
	data, err := cmd.Output()
	if err != nil {
		return
	}
	var pages int64
	var free bool
	for line := range strings.SplitSeq(string(data), "\n") {
		key, count, _ := strings.Cut(line, ":")
		if key == "Pages free" || key == "Pages inactive" {
			n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(count), "."), 10, 64)
			if err != nil {
				return
			}
			pages += n
			free = free || key == "Pages free"
		}
	}
	if free {
		h.RAMMB = int64(total >> 20)
		h.FreeMB = pages * int64(unix.Getpagesize()) >> 20
	}
}
