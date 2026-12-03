//go:build !windows

package adapter

import (
	"os"
	"os/exec"
	"syscall"
)

func configureProbeCommand(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killProbeCommand(command *exec.Cmd) {
	if command.Process == nil {
		return
	}
	_ = syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	_ = command.Process.Kill()
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}

func resolveExecutableFile(path string) (string, bool) {
	if executableFile(path) {
		return path, true
	}
	return "", false
}
