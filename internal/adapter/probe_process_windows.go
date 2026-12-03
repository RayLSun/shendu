//go:build windows

package adapter

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func configureProbeCommand(_ *exec.Cmd) {}

func killProbeCommand(command *exec.Cmd) {
	if command.Process != nil {
		_ = command.Process.Kill()
	}
}

// executableFile mirrors exec.LookPath on Windows: every regular file has
// mode 0666, so the POSIX permission bit says nothing. A file is runnable
// when it carries an extension PATHEXT resolves.
func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".exe", ".cmd", ".bat", ".com":
		return true
	}
	return false
}

// resolveExecutableFile mirrors exec.LookPath for explicit paths: on Windows
// exec.Command does not append PATHEXT, so an extensionless launcher such as
// runtime/cli/bin/dsh must be resolved to dsh.cmd before it can run.
func resolveExecutableFile(path string) (string, bool) {
	if executableFile(path) {
		return path, true
	}
	if filepath.Ext(path) != "" {
		return "", false
	}
	for _, ext := range []string{".exe", ".cmd", ".bat", ".com"} {
		if executableFile(path + ext) {
			return path + ext, true
		}
	}
	return "", false
}
