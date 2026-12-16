package omptest

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// ReapHelpers runs only in the serial, opt-in integration test process.
// OMP detaches its profile daemon. A container without an init (e.g. PID 1
// is tail) will otherwise accumulate one zombie per temporary profile. Set
// the test process as the closer ancestor so it can collect these helpers
// after the ordinary cmd.Wait and cleanup callbacks have finished.
func ReapHelpers(t testing.TB) {
	t.Helper()
	// Use the adapter's normal daemon lifecycle with isolated profiles.
	// Never attach to a developer's explicit daemon endpoint.
	t.Setenv("OMP_DAEMON_IDLE_GRACE_MS", "")
	t.Setenv("OMP_DAEMON_DIR", "")
	t.Setenv("OMP_DAEMON_TCP", "")
	var info unix.Siginfo
	if unix.Waitid(unix.P_ALL, 0, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil) != unix.ECHILD {
		// Another fixture already owns children. Never wait on its behalf.
		t.Log("OMP test helper reaping left to the existing process supervisor")
		return
	}
	if err := unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0); err != nil {
		t.Fatalf("enable fixture child collection: %v", err)
	}
	t.Cleanup(func() {
		defer unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 0, 0, 0, 0)
		// After an SSH disconnect, the remaining side of a remote probe
		// can still be waiting for an SDK command with a 30s timeout.
		deadline := time.Now().Add(40 * time.Second)
		stopAfter := time.Now().Add(time.Second)
		var collected int
		for {
			var status unix.WaitStatus
			pid, err := unix.Wait4(-1, &status, unix.WNOHANG, nil)
			switch {
			case err == unix.ECHILD:
				t.Logf("collected %d detached fixture processes", collected)
				return
			case err == unix.EINTR:
				continue
			case err != nil:
				t.Errorf("collect OMP test helpers: %v", err)
				return
			case pid > 0:
				collected++
			case time.Now().After(deadline):
				t.Errorf("fixture still has running processes after cleanup (collected %d)", collected)
				return
			default:
				if time.Now().After(stopAfter) {
					stopFixtureDaemons(t)
					stopAfter = time.Now().Add(5 * time.Second)
				}
				time.Sleep(30 * time.Millisecond)
			}
		}
	})
}

// Blob storage, LSP and other native units can hold a daemon long past
// OMP_DAEMON_IDLE_GRACE_MS. Only shut down direct children adopted by this
// test process. Production workers never signal the shared profile daemon.
func stopFixtureDaemons(t testing.TB) {
	t.Helper()
	// /proc/self/task/*/children requires CONFIG_CHECKPOINT_RESTORE.
	// Use the standard status fields, available on minimal cloud kernels.
	parent := "\nPPid:\t" + strconv.Itoa(os.Getpid()) + "\n"
	processes, _ := filepath.Glob("/proc/[0-9]*/status")
	for _, path := range processes {
		data, err := os.ReadFile(path)
		if err != nil || !strings.HasPrefix(string(data), "Name:\tomp daemon\n") || !strings.Contains(string(data), parent) {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		if err != nil || pid <= 1 {
			continue
		}
		if err := unix.Kill(pid, unix.SIGTERM); err != nil && err != unix.ESRCH {
			t.Errorf("stop fixture daemon: %v", err)
		}
	}
}
