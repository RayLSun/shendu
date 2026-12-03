package adapter

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCodexHooksPathRespectsCODEXHOME(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	want := filepath.Join(root, "hooks.json")
	if got := CodexHooksPath(); got != want {
		t.Fatalf("CodexHooksPath() = %q, want %q", got, want)
	}
}

func TestInstallCodexHooksPreservesUnknownAndIsIdempotent(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		t.Fatal(err)
	}
	initial := `{
  "custom_top_level": {"keep": true},
  "hooks": {
    "SessionStart": [
      {"hooks": [{"type": "command", "command": "orca-hook", "timeout": 10}]}
    ],
    "FutureHook": [
      {"hooks": [{"type": "command", "command": "future-hook"}]}
    ]
  }
}`
	if err := os.WriteFile(configPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	executable := "/Applications/神都/bin/shendu"

	first, err := InstallCodexHooks(configPath, "codex", executable, false)
	if err != nil {
		t.Fatalf("first InstallCodexHooks: %v", err)
	}
	if !first.Changed || first.BackupPath == "" {
		t.Fatalf("first install = %+v, want changed with backup", first)
	}
	installed, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(installed, &document); err != nil {
		t.Fatalf("installed hooks JSON is invalid: %v\n%s", err, installed)
	}
	custom, _ := document["custom_top_level"].(map[string]any)
	if custom["keep"] != true {
		t.Fatalf("custom top-level field was not preserved: %+v", document)
	}
	hooks, _ := document["hooks"].(map[string]any)
	if _, ok := hooks["FutureHook"]; !ok {
		t.Fatalf("unknown hook event was not preserved: %+v", hooks)
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"} {
		groups, ok := hooks[event].([]any)
		if !ok || len(groups) == 0 {
			t.Fatalf("hooks.%s = %#v, want at least one group", event, hooks[event])
		}
		handler := findManagedCodexHandlerForTest(t, groups)
		command, _ := handler["command"].(string)
		commandWindows, _ := handler["commandWindows"].(string)
		if !strings.Contains(command, codexManagedMarker) || !strings.Contains(command, "hook codex") {
			t.Fatalf("hooks.%s command = %q", event, command)
		}
		if !strings.Contains(commandWindows, codexManagedMarker) || !strings.Contains(commandWindows, "hook codex") {
			t.Fatalf("hooks.%s commandWindows = %q", event, commandWindows)
		}
		if fmt.Sprint(handler["timeout"]) != "3" {
			t.Fatalf("hooks.%s timeout = %v, want 3", event, handler["timeout"])
		}
	}
	sessionGroups := hooks["SessionStart"].([]any)
	if len(sessionGroups) != 2 {
		t.Fatalf("SessionStart groups = %d, want existing Orca group plus Shendu group", len(sessionGroups))
	}
	orcaGroup := sessionGroups[0].(map[string]any)
	orcaHandler := orcaGroup["hooks"].([]any)[0].(map[string]any)
	if orcaHandler["command"] != "orca-hook" {
		t.Fatalf("existing Orca hook was not preserved: %+v", orcaHandler)
	}
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no chmod; every file reports 0666 regardless.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("hooks mode = %o, want 600", info.Mode().Perm())
	}

	second, err := InstallCodexHooks(configPath, "codex", executable, false)
	if err != nil {
		t.Fatalf("second InstallCodexHooks: %v", err)
	}
	if second.Changed || second.BackupPath != "" {
		t.Fatalf("second install was not idempotent: %+v", second)
	}
	if again, err := os.ReadFile(configPath); err != nil || string(again) != string(installed) {
		t.Fatalf("idempotent install rewrote hooks file: err=%v\nfirst=%s\nsecond=%s", err, installed, again)
	}
	backups, err := filepath.Glob(configPath + ".shendu-backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backups = %v, err=%v, want one", backups, err)
	}
}

func findManagedCodexHandlerForTest(t *testing.T, groups []any) map[string]any {
	t.Helper()
	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]any)
		if !ok {
			continue
		}
		handlers, _ := group["hooks"].([]any)
		for _, rawHandler := range handlers {
			handler, ok := rawHandler.(map[string]any)
			if !ok {
				continue
			}
			command, _ := handler["command"].(string)
			if strings.Contains(command, codexManagedMarker) {
				return handler
			}
		}
	}
	t.Fatalf("managed Shendu handler not found in %#v", groups)
	return nil
}

func TestInstallCodexHooksRejectsInvalidJSONWithoutOverwrite(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "hooks.json")
	invalid := []byte(`{"hooks": {broken`)
	if err := os.WriteFile(configPath, invalid, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallCodexHooks(configPath, "codex", "/bin/shendu", false); err == nil {
		t.Fatal("invalid JSON unexpectedly succeeded")
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(invalid) {
		t.Fatalf("invalid hooks file was overwritten:\n%s", after)
	}
}

func TestInstallCodexHooksReplacesOnlyManagedHandlers(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "hooks.json")
	initial := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-stop"},{"type":"command","command":"old-shendu --managed-by shendu","timeout":5}]}]}}`
	if err := os.WriteFile(configPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := InstallCodexHooks(configPath, "codex", "/bin/shendu", false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("stale managed handler was not replaced")
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	groups := document["hooks"].(map[string]any)["Stop"].([]any)
	if len(groups) != 2 {
		t.Fatalf("Stop groups = %d, want user group plus Shendu group", len(groups))
	}
	userHandler := groups[0].(map[string]any)["hooks"].([]any)[0].(map[string]any)
	if userHandler["command"] != "user-stop" {
		t.Fatalf("user Stop handler changed: %+v", userHandler)
	}
}

func TestSummarizeCodexHookTrust(t *testing.T) {
	makeResponse := func(overrides map[string]string, omit ...string) codexHookListResponse {
		events := []string{"sessionStart", "userPromptSubmit", "stop", "sessionEnd"}
		response := codexHookListResponse{Data: make([]struct {
			Hooks []struct {
				Key         string `json:"key"`
				EventName   string `json:"eventName"`
				Command     string `json:"command"`
				Enabled     bool   `json:"enabled"`
				TrustStatus string `json:"trustStatus"`
			} `json:"hooks"`
			Warnings []string `json:"warnings"`
			Errors   []any    `json:"errors"`
		}, 1)}
		entry := &response.Data[0]
		for _, event := range events {
			skip := false
			for _, omitted := range omit {
				if event == omitted {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
			status := overrides[event]
			if status == "" {
				status = "trusted"
			}
			entry.Hooks = append(entry.Hooks, struct {
				Key         string `json:"key"`
				EventName   string `json:"eventName"`
				Command     string `json:"command"`
				Enabled     bool   `json:"enabled"`
				TrustStatus string `json:"trustStatus"`
			}{
				Key:         event + ":0:0",
				EventName:   event,
				Command:     "/tmp/shendu hook codex --managed-by shendu",
				Enabled:     true,
				TrustStatus: status,
			})
		}
		return response
	}

	tests := []struct {
		name           string
		response       codexHookListResponse
		wantReady      bool
		wantDetailPart string
	}{
		{
			name:           "all four trusted",
			response:       makeResponse(nil),
			wantReady:      true,
			wantDetailPart: "4 个生命周期 hooks",
		},
		{
			name:           "managed accepted",
			response:       makeResponse(map[string]string{"stop": "managed"}),
			wantReady:      true,
			wantDetailPart: "4 个生命周期 hooks",
		},
		{
			name:           "missing hook",
			response:       makeResponse(nil, "sessionEnd"),
			wantReady:      false,
			wantDetailPart: "sessionEnd",
		},
		{
			name:           "untrusted hook",
			response:       makeResponse(map[string]string{"stop": "untrusted"}),
			wantReady:      false,
			wantDetailPart: "stop",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ready, detail := summarizeCodexHookTrust(test.response)
			if ready != test.wantReady {
				t.Fatalf("ready = %v, want %v; detail=%s", ready, test.wantReady, detail)
			}
			if !strings.Contains(detail, test.wantDetailPart) {
				t.Fatalf("detail = %q, want containing %q", detail, test.wantDetailPart)
			}
		})
	}
}
