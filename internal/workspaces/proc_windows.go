//go:build windows

package workspaces

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

const createNewProcessGroup = 0x00000200

func killTree(pid int) error {
	return exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
}

// prepareCmd: own process group, kill the whole tree on cancel, bounded wait for pipes.
func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNewProcessGroup}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return killTree(cmd.Process.Pid)
	}
	cmd.WaitDelay = 2 * time.Second
}

// reapCmd: after the command ended, kill whatever it left.
func reapCmd(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = killTree(cmd.Process.Pid)
	}
}
