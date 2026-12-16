//go:build !linux

package omptest

import "testing"

func ReapHelpers(t testing.TB) {
	t.Helper()
	t.Setenv("OMP_DAEMON_IDLE_GRACE_MS", "100")
}
