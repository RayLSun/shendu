//go:build windows

package adapter

import "os/exec"

func configureProbeCommand(_ *exec.Cmd) {}

func killProbeCommand(command *exec.Cmd) {
	if command.Process != nil {
		_ = command.Process.Kill()
	}
}
