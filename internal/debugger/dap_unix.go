//go:build unix

package debugger

import (
	"os/exec"
	"syscall"
)

// ownProcessGroup puts lldb-dap and what it starts in a process group of their own.
func ownProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProcessGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
