// Package testutil holds helpers shared by test suites that fake Agent
// executables with POSIX shell scripts.
package testutil

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// WriteShellExecutable writes a POSIX sh script and returns the path exec
// should run. On Windows it additionally writes a .cmd shim that runs the
// untouched script through Git for Windows' bash, so exec.LookPath finds the
// fake via PATHEXT and exit codes propagate. The test is skipped when no Git
// Bash is installed, because the sh fixtures cannot be executed there.
func WriteShellExecutable(t testing.TB, dir, name, script string) string {
	t.Helper()
	scriptPath := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		scriptPath += ".sh"
	}
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("write shell executable %s: %v", name, err)
	}
	if runtime.GOOS != "windows" {
		return scriptPath
	}
	shim := filepath.Join(dir, name+".cmd")
	body := "@echo off\r\n\"" + gitBash(t) + "\" \"" + scriptPath + "\" %*\r\nexit /b %ERRORLEVEL%\r\n"
	if err := os.WriteFile(shim, []byte(body), 0o644); err != nil {
		t.Fatalf("write shim %s: %v", name, err)
	}
	return shim
}

// gitBash returns the Git for Windows bash. The WSL bash on PATH is never
// used: it cannot run scripts that live in the Windows filesystem.
func gitBash(t testing.TB) string {
	t.Helper()
	var candidates []string
	for _, root := range []string{os.Getenv("ProgramW6432"), os.Getenv("ProgramFiles")} {
		if root != "" {
			candidates = append(candidates, filepath.Join(root, "Git", "bin", "bash.exe"))
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		candidates = append(candidates, filepath.Join(local, "Programs", "Git", "bin", "bash.exe"))
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	t.Skip("Windows tests with sh fixtures need Git for Windows (bash.exe)")
	return ""
}
