//go:build unix

package execreceiver

import (
	"os/exec"
	"syscall"
)

// configureCmd puts the child in its own process group and overrides the
// context-cancel function so that cancellation kills the whole group,
// not just the shell process (which would leave grandchildren like `sleep` alive).
func configureCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process != nil {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return nil
	}
}

func killProcess(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
