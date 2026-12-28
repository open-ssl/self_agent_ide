//go:build !windows

package workspaces

import (
	"os/exec"
	"syscall"
	"time"
)

// prepareCmd: own process group, kill the whole group on cancel, bounded wait for pipes.
func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}

// reapCmd: after the command ended, kill whatever it left in its group.
func reapCmd(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
