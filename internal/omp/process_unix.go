//go:build unix

package omp

import (
	"os"
	"syscall"
)

func killTree(p *os.Process) {
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}
