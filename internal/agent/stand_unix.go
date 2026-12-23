//go:build !windows

package agent

import (
	"os/exec"
	"syscall"
)

// standProcAttr: the started server leads its own process group, so stopping it stops its children.
func standProcAttr() *syscall.SysProcAttr { return &syscall.SysProcAttr{Setpgid: true} }

func killGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		go func() { _ = cmd.Wait() }()
	}
}
