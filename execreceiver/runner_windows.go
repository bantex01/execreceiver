//go:build windows

package execreceiver

import "os/exec"

func configureCmd(_ *exec.Cmd) {}

func killProcess(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}
