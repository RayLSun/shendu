package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeKindKnowsClaudeAndPi(t *testing.T) {
	for name, want := range map[string]string{"claude": "claude", "claude-code": "claude", "pi": "pi", "pi-agent": "pi", "spider": "generic", "pipeline": "generic"} {
		if got := NormalizeKind("", name); got != want {
			t.Fatalf("NormalizeKind(%q) = %q, want %q", name, got, want)
		}
	}
}

// Claude Code hooks share the Codex dialect but live inside settings.json
// next to user keys and other tools' hooks (Orca). Install must keep both.
func TestInstallClaudeHooksPreservesSettingsAndForeignHooks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	user := `{"permissions":{"allow":"Bash(ls)","deny":"Bash(rm)"},"hooks":{"UserPromptSubmit":[{"matcher":"*","hooks":[{"type":"command","command":"C:\\Windows\\System32\\cmd.exe","args":["/d","/c","orca-agent-hook.exe claude"]}]}]}}`
	if err := os.WriteFile(path, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := InstallClaudeHooks(path, "claude", `D:\Tools\shendu.exe`, false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.BackupPath == "" {
		t.Fatalf("first install must change and back up: %+v", result)
	}
	raw, _ := os.ReadFile(path)
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("settings no longer parse: %v\n%s", err, raw)
	}
	perms := doc["permissions"].(map[string]any)
	if perms["allow"] != "Bash(ls)" || perms["deny"] != "Bash(rm)" {
		t.Fatalf("user settings lost: %v", doc)
	}
	submit := doc["hooks"].(map[string]any)["UserPromptSubmit"].([]any)
	foundOrca, foundManaged := false, false
	for _, g := range submit {
		for _, h := range g.(map[string]any)["hooks"].([]any) {
			hm := h.(map[string]any)
			if args, ok := hm["args"].([]any); ok && len(args) == 3 && strings.Contains(args[2].(string), "orca-agent-hook.exe") {
				foundOrca = true
			}
			if strings.Contains(hm["command"].(string), "--managed-by shendu") && hm["timeout"] == float64(30) {
				foundManaged = true
			}
		}
	}
	if !foundOrca || !foundManaged {
		t.Fatalf("orca=%v managed=%v hooks=%s", foundOrca, foundManaged, raw)
	}
	second, err := InstallClaudeHooks(path, "claude", `D:\Tools\shendu.exe`, false)
	if err != nil || second.Changed {
		t.Fatalf("second install must be idempotent: %+v %v", second, err)
	}
}

func TestDetectClaudeWithSettingsIsLevelA(t *testing.T) {
	detection := detectWithSignals("claude", "claude", capabilitySignals{ClaudeHooks: true})
	if detection.Level != LevelA || detection.Adapter != "claude-hooks" {
		t.Fatalf("detection = %s/%s", detection.Level, detection.Adapter)
	}
	requireUserStep(t, detection.NextSteps, "新建")
	if detection.InstructionTarget == "" || !strings.Contains(detection.InstructionTarget, "CLAUDE.md") {
		t.Fatalf("instruction target = %q", detection.InstructionTarget)
	}
	if d := detectWithSignals("claude", "claude", capabilitySignals{}); d.Adapter != "process-wrapper" {
		t.Fatalf("without settings: %s", d.Adapter)
	}
}

// pi exposes lifecycle only through a TypeScript extension; init ships it as
// an embedded asset with the shendu path baked in.
func TestInstallPiExtensionWritesManagedFileIdempotently(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "extensions", "shendu")
	result, err := InstallPiExtension(dir, `C:\Tools\shendu.exe`, "pi", false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("first install must change")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "index.ts"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "{{") || !strings.Contains(text, `C:\\Tools\\shendu.exe`) {
		t.Fatalf("executable not baked safely:\n%s", text)
	}
	for _, want := range []string{`pi.on("session_start"`, `pi.on("input"`, `pi.on("turn_end"`, `pi.on("session_shutdown"`, `"session.started"`, `"turn.started"`, `"turn.completed"`, `"session.ended"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("extension missing %s", want)
		}
	}
	second, err := InstallPiExtension(dir, `C:\Tools\shendu.exe`, "pi", false)
	if err != nil || second.Changed {
		t.Fatalf("second install must be idempotent: %+v %v", second, err)
	}
	dry, err := InstallPiExtension(filepath.Join(t.TempDir(), "dry"), `x`, "pi", true)
	if err != nil || !dry.Changed {
		t.Fatalf("dry-run must report change: %+v %v", dry, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Join(t.TempDir(), "dry"), "index.ts")); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote a file")
	}
}

func TestDetectPiWithRuntimeIsLevelAWithMCP(t *testing.T) {
	detection := detectWithSignals("pi", "pi", capabilitySignals{BinaryPath: "/bin/pi", MCPCLI: true})
	if detection.Level != LevelA || detection.Adapter != "pi-extension" {
		t.Fatalf("detection = %s/%s", detection.Level, detection.Adapter)
	}
	requireUserStep(t, detection.NextSteps, "重启")
	if !strings.Contains(strings.Join(detection.Capabilities, ","), "mcp") {
		t.Fatalf("mcp capability not reported: %v", detection.Capabilities)
	}
	if d := detectWithSignals("pi", "pi", capabilitySignals{}); d.Adapter != "process-wrapper" {
		t.Fatalf("without runtime: %s", d.Adapter)
	}
}

func TestStandingInstructionsPathClaudeAndPi(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("USERPROFILE", t.TempDir())
	if got := StandingInstructionsPath("claude"); !strings.HasSuffix(got, filepath.Join(".claude", "CLAUDE.md")) {
		t.Fatalf("claude = %q", got)
	}
	if got := StandingInstructionsPath("pi"); !strings.HasSuffix(got, filepath.Join(".pi", "agent", "AGENTS.md")) {
		t.Fatalf("pi = %q", got)
	}
}
