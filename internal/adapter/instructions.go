package adapter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Standing instructions are what make agents keep writing semantic events
// (checkpoint, decision, handoff) in later sessions: hooks can only observe
// lifecycle, not decide that a checkpoint happened. Shendu installs a marked
// block into the host's global instruction file and never touches anything
// outside the markers.
const (
	instructionsStartMarker = "<!-- shendu:task-tracking -->"
	instructionsEndMarker   = "<!-- shendu:task-tracking end -->"

	standingInstructionsBlock = `## 任务跟踪（shendu）

当 shendu 的任务工具（` + "`task_context`、`task_claim`、`task_checkpoint`、`decision_record`、`task_handoff`" + `）在当前会话可用时：

- 开始任务前先调用 ` + "`task_context`" + ` 读取最新交接；需要写入时用 ` + "`task_claim`" + ` 领取租约。
- 阶段性进展写 ` + "`task_checkpoint`" + `；关键选择写 ` + "`decision_record`" + `。
- 结束会话前必须调用 ` + "`task_handoff`" + `，写明：已完成、未完成、失败尝试、风险、下一步。`
)

// StandingInstructionsPath is the host's global instruction file: the one
// place that applies to every project on the machine.
func StandingInstructionsPath(kind string) string {
	home, _ := os.UserHomeDir()
	switch kind {
	case "codex":
		if value := strings.TrimSpace(os.Getenv("CODEX_HOME")); value != "" {
			return filepath.Join(value, "AGENTS.md")
		}
		return filepath.Join(home, ".codex", "AGENTS.md")
	case "deepseek":
		if value := strings.TrimSpace(os.Getenv("DSH_HOME")); value != "" {
			return filepath.Join(value, "AGENTS.md")
		}
		return filepath.Join(home, ".dsh", "AGENTS.md")
	case "hermes":
		if value := strings.TrimSpace(os.Getenv("HERMES_HOME")); value != "" {
			return filepath.Join(value, "SOUL.md")
		}
		return filepath.Join(home, ".hermes", "SOUL.md")
	case "claude":
		if value := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); value != "" {
			return filepath.Join(value, "CLAUDE.md")
		}
		return filepath.Join(home, ".claude", "CLAUDE.md")
	case "pi":
		return filepath.Join(PiAgentDir(), "AGENTS.md")
	}
	return ""
}

// InstallStandingInstructions upserts the managed block in path, preserving
// all other content, backing up before the first mutation. Idempotent.
func InstallStandingInstructions(path string, dryRun bool) (InstallResult, error) {
	result := InstallResult{ConfigPath: path, Description: "standing instructions -> " + path}
	original, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	content := string(original)
	block := instructionsStartMarker + "\n" + standingInstructionsBlock + "\n" + instructionsEndMarker + "\n"

	var updated string
	start := strings.Index(content, instructionsStartMarker)
	end := strings.Index(content, instructionsEndMarker)
	switch {
	case start >= 0 && end > start:
		updated = content[:start] + block + strings.TrimPrefix(content[end+len(instructionsEndMarker):], "\n")
	case start >= 0 || end >= 0:
		return result, fmt.Errorf("%s contains a lone shendu marker; fix it manually", path)
	case strings.TrimSpace(content) == "":
		updated = block
	default:
		updated = strings.TrimRight(content, "\n") + "\n\n" + block
	}
	if updated == content {
		return result, nil
	}
	result.Changed = true
	if dryRun {
		return result, nil
	}
	if len(original) > 0 {
		result.BackupPath = path + ".shendu-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		if err := os.WriteFile(result.BackupPath, original, 0o600); err != nil {
			return result, fmt.Errorf("backup %s: %w", path, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return result, err
	}
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		return result, fmt.Errorf("write standing instructions: %w", err)
	}
	return result, nil
}
