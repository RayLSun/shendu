package adapter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func writeDSHBridge(t *testing.T, home string) {
	t.Helper()
	pkg := filepath.Join(home, "profiles", "node_modules", "@deepseek-ai", "dsh-hooks-codex")
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"name":"@deepseek-ai/dsh-hooks-codex"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProbeDSHHooksBridge(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DSH_HOME", home)
	if probeCapabilitySignalsWithOptions("deepseek-harness", "deepseek", DetectionOptions{}).DSHHooksBridge {
		t.Fatal("bridge reported without the package installed")
	}
	writeDSHBridge(t, home)
	if !probeCapabilitySignalsWithOptions("deepseek-harness", "deepseek", DetectionOptions{}).DSHHooksBridge {
		t.Fatal("bridge not detected under DSH_HOME")
	}
}

func TestDetectDeepSeekWithHooksBridgeIsLevelAWithoutSessionEnd(t *testing.T) {
	detection := detectWithSignals("deepseek-harness", "deepseek", capabilitySignals{DSHHooksBridge: true})
	if detection.Level != LevelA || detection.Adapter != "dsh-hooks" || !detection.AutoInstall {
		t.Fatalf("detection = %s/%s auto=%v, want A/dsh-hooks/auto", detection.Level, detection.Adapter, detection.AutoInstall)
	}
	covered := strings.Join(detection.AutoCoveredEvents, ",")
	if strings.Contains(covered, "session.ended") {
		t.Fatalf("DSH has no SessionEnd; covered = %v", detection.AutoCoveredEvents)
	}
	for _, want := range []string{"session.started", "turn.started", "turn.completed"} {
		if !strings.Contains(covered, want) {
			t.Fatalf("missing %s in %v", want, detection.AutoCoveredEvents)
		}
	}
}

func TestDetectDeepSeekWithoutBridgeStaysWrapperAndExplainsUpgrade(t *testing.T) {
	detection := detectWithSignals("deepseek-harness", "deepseek", capabilitySignals{})
	if detection.Adapter != "process-wrapper" || detection.Level != LevelB {
		t.Fatalf("detection = %s/%s, want B/process-wrapper", detection.Level, detection.Adapter)
	}
	if !strings.Contains(strings.Join(detection.Warnings, " "), dshHooksBridgePlugin) {
		t.Fatalf("warnings must name the missing bridge: %v", detection.Warnings)
	}
	if !strings.Contains(strings.Join(detection.Instructions, " "), "A 级") {
		t.Fatalf("instructions must explain how to reach A level: %v", detection.Instructions)
	}
}

func TestInstallDSHHooksMountsBridgeAndPreservesUserPatch(t *testing.T) {
	dir := t.TempDir()
	patch := filepath.Join(dir, "cordis.patch.yml")
	user := "# user comment\n- id: llm-pi-ai\n  name: \"@deepseek-ai/dsh-llm-pi-ai\"\n  config:\n    providers:\n      tencent-token:\n        apiKeyEnv: TENCENT_TOKEN_API_KEY\n"
	if err := os.WriteFile(patch, []byte(user), 0o600); err != nil {
		t.Fatal(err)
	}
	hooks := filepath.Join(dir, "shendu-dsh", "hooks.json")

	result, err := InstallDSHHooks(hooks, patch, "deepseek-harness", `/bin/shendu`, false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.BackupPath == "" {
		t.Fatalf("first install must change and back up: %+v", result)
	}
	raw, _ := os.ReadFile(patch)
	var entries []map[string]any
	if err := yaml.Unmarshal(raw, &entries); err != nil {
		t.Fatalf("patch no longer parses: %v\n%s", err, raw)
	}
	if len(entries) != 2 || entries[0]["id"] != "llm-pi-ai" || entries[0]["config"].(map[string]any)["providers"] == nil {
		t.Fatalf("user entry not preserved: %s", raw)
	}
	managed := entries[1]
	if managed["id"] != "shendu-hooks-codex" || managed["name"] != "@deepseek-ai/dsh-hooks-codex" {
		t.Fatalf("managed entry = %+v", managed)
	}
	if managed["config"].(map[string]any)["configPath"] != hooks {
		t.Fatalf("configPath = %v, want %s", managed["config"], hooks)
	}
	if !strings.Contains(string(raw), "# user comment") {
		t.Fatalf("user comment dropped:\n%s", raw)
	}

	var hooksDoc struct {
		Hooks map[string][]struct {
			Hooks []map[string]any `json:"hooks"`
		} `json:"hooks"`
	}
	hooksRaw, _ := os.ReadFile(hooks)
	if err := json.Unmarshal(hooksRaw, &hooksDoc); err != nil {
		t.Fatal(err)
	}
	if len(hooksDoc.Hooks) != 3 || hooksDoc.Hooks["SessionEnd"] != nil {
		t.Fatalf("DSH hooks = %v, want exactly the 3 supported events", hooksDoc.Hooks)
	}
	if timeout := hooksDoc.Hooks["SessionStart"][0].Hooks[0]["timeout"]; timeout != float64(30) {
		t.Fatalf("timeout = %v, want 30 (cold service start can take 8s)", timeout)
	}

	second, err := InstallDSHHooks(hooks, patch, "deepseek-harness", `/bin/shendu`, false)
	if err != nil {
		t.Fatal(err)
	}
	if second.Changed {
		t.Fatal("second install must be idempotent")
	}
}

func TestInstallDSHHooksDryRunWritesNothing(t *testing.T) {
	dir := t.TempDir()
	patch := filepath.Join(dir, "cordis.patch.yml")
	hooks := filepath.Join(dir, "shendu-dsh", "hooks.json")
	result, err := InstallDSHHooks(hooks, patch, "deepseek-harness", `/bin/shendu`, true)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("dry-run must report the pending change")
	}
	for _, path := range []string{patch, hooks} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("dry-run wrote %s", path)
		}
	}
}
