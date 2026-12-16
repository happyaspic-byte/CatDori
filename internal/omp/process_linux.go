package omp

import (
	"os/exec"
	"syscall"
)

// The agent's lifetime is bounded by the durable worker supervisor, not by
// an SSH connection to the hub.
func isolate(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
