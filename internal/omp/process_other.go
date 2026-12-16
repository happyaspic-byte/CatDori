//go:build !unix

package omp

import (
	"os"
	"os/exec"
)

func isolate(cmd *exec.Cmd)  {}
func killTree(p *os.Process) { _ = p.Kill() }
