package adapter

import (
	"os"
	"path/filepath"
	"strings"
)

// ClaudeCode hooks use the same dialect as Codex (SessionStart /
// UserPromptSubmit / Stop command hooks) but live inside settings.json next to
// the user's permissions and other tools' hooks.

// ClaudeSettingsPath is the user-level settings file Claude Code reads.
func ClaudeSettingsPath() string {
	if value := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); value != "" {
		return filepath.Join(value, "settings.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude", "settings.json")
}

// claudeHooksAvailable reports evidence that Claude Code is installed: its
// config directory or shell marker exists. The hook contract itself is a
// stable Claude Code feature with no version probe available.
func claudeHooksAvailable() bool {
	if strings.TrimSpace(os.Getenv("CLAUDECODE")) != "" {
		return true
	}
	if value := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); value != "" {
		if info, err := os.Stat(value); err == nil && info.IsDir() {
			return true
		}
	}
	home, _ := os.UserHomeDir()
	if info, err := os.Stat(filepath.Join(home, ".claude")); err == nil {
		return info.IsDir()
	}
	return false
}

// SessionEnd is omitted: Claude Code's end hook is not reliably delivered
// across versions, matching the Hermes decision.
var claudeHookEvents = []struct {
	hook  string
	event string
}{
	{hook: "SessionStart", event: "session.started"},
	{hook: "UserPromptSubmit", event: "turn.started"},
	{hook: "Stop", event: "turn.completed"},
}

// InstallClaudeHooks merges Shendu handlers into settings.json, preserving
// every other key and every foreign hook. Idempotent.
func InstallClaudeHooks(settingsPath, agentName, executable string, dryRun bool) (InstallResult, error) {
	return installCodexHooks(firstNonEmpty(settingsPath, ClaudeSettingsPath()), agentName, executable, dryRun,
		claudeHookEvents, dshHookTimeout, "Claude Code lifecycle hooks -> shendu hook codex")
}
