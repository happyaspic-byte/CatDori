//go:build unix

package gitops

import (
	"os/exec"
	"syscall"
)

// A cancelled build can otherwise leave its compiler or test runner alive.
func isolateProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = processAttributes()
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
