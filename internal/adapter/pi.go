package adapter

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed assets/pi-extension.ts
var piExtensionTemplate string

// PiAgentDir is pi's per-user agent directory.
func PiAgentDir() string {
	if value := strings.TrimSpace(os.Getenv("PI_HOME")); value != "" {
		return value
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".pi", "agent")
}

// PiExtensionDir is the managed extension directory; pi auto-discovers
// extensions/*/index.ts under its agent directory, so no install step exists.
func PiExtensionDir() string { return filepath.Join(PiAgentDir(), "extensions", "shendu") }

// PiMCPAddArgs is the argv for `pi mcp add` registering the Shendu server.
func PiMCPAddArgs(executable, agentName string) []string {
	return []string{"mcp", "add", "shendu", "--", executable, "mcp", "--agent", agentName}
}

// piMCPManagementHelp matches pi's own `mcp --help` shape, which has no `get`.
func piMCPManagementHelp(output string) bool {
	low := strings.ToLower(output)
	for _, word := range []string{"mcp", "add", "remove", "list"} {
		if !strings.Contains(low, word) {
			return false
		}
	}
	return true
}

// InstallPiExtension writes the managed extension with the Shendu executable
// path baked in. Idempotent; dry-run writes nothing.
func InstallPiExtension(dir, executable, agentName string, dryRun bool) (InstallResult, error) {
	result := InstallResult{ConfigPath: filepath.Join(dir, "index.ts"), Description: "pi extension -> shendu hook pi"}
	exe, err := json.Marshal(executable)
	if err != nil {
		return result, err
	}
	agent, err := json.Marshal(agentName)
	if err != nil {
		return result, err
	}
	content := strings.NewReplacer("{{SHENDU_EXECUTABLE}}", string(exe), "{{PI_AGENT}}", string(agent)).Replace(piExtensionTemplate)
	existing, err := os.ReadFile(result.ConfigPath)
	if err == nil && string(existing) == content {
		return result, nil
	}
	if err != nil && !os.IsNotExist(err) {
		return result, err
	}
	result.Changed = true
	if dryRun {
		return result, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return result, fmt.Errorf("create pi extension directory: %w", err)
	}
	if err := os.WriteFile(result.ConfigPath, []byte(content), 0o600); err != nil {
		return result, fmt.Errorf("write pi extension: %w", err)
	}
	return result, nil
}
