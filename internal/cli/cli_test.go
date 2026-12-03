package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/adapter"
	"github.com/RayLSun/shendu/internal/api"
	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/skill"
	"github.com/RayLSun/shendu/internal/store"
	"github.com/RayLSun/shendu/pkg/model"
)

func TestNormalizeFlagArgsAllowsOptionsAfterPositionals(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	_ = fs.String("agent", "", "agent")
	_ = fs.Bool("json", false, "json")
	_ = fs.Int("lease-seconds", 0, "lease")

	got := normalizeFlagArgs(fs, []string{"task-id", "--agent", "codex", "--json", "--lease-seconds", "-1"})
	want := []string{"--agent", "codex", "--json", "--lease-seconds", "-1", "task-id"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeFlagArgs() = %#v, want %#v", got, want)
	}
}

func TestNormalizeFlagArgsKeepsOptionsBeforePositionals(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	_ = fs.String("agent", "", "agent")
	_ = fs.Bool("json", false, "json")

	got := normalizeFlagArgs(fs, []string{"--agent", "codex", "--json", "task-id"})
	want := []string{"--agent", "codex", "--json", "task-id"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeFlagArgs() = %#v, want %#v", got, want)
	}
}

func TestConnectUsesSHENDUURLFromEnvironment(t *testing.T) {
	var requested domain.AgentConnectRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agents/connect" {
			t.Errorf("path = %q, want /api/v1/agents/connect", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&requested); err != nil {
			t.Errorf("decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(domain.AgentConnectResponse{
			Agent: domain.Agent{
				ID:   "agent-id",
				Name: requested.Name,
				Kind: requested.Kind,
			},
			Token:   "test-token",
			BaseURL: serverURL(r),
			Guide:   "guide",
		})
	}))
	defer server.Close()

	configDir := t.TempDir()
	t.Setenv("SHENDU_URL", server.URL)
	t.Setenv("SHENDU_CONFIG_DIR", configDir)
	if err := runConnect([]string{"--agent", "env-agent", "--kind", "codex", "--no-start"}); err != nil {
		t.Fatalf("runConnect: %v", err)
	}
	if requested.Name != "env-agent" || requested.Kind != "codex" {
		t.Fatalf("connect request = %+v", requested)
	}

	data, err := os.ReadFile(filepath.Join(configDir, "agents", "env-agent.json"))
	if err != nil {
		t.Fatalf("read agent config: %v", err)
	}
	var cfg agentConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatalf("decode agent config: %v", err)
	}
	if cfg.BaseURL != server.URL {
		t.Fatalf("config base URL = %q, want %q", cfg.BaseURL, server.URL)
	}
	if cfg.Token != "test-token" {
		t.Fatalf("config token = %q, want test-token", cfg.Token)
	}
}

func serverURL(r *http.Request) string {
	return "http://" + r.Host
}

func TestLoadAgentURLPrecedence(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("SHENDU_CONFIG_DIR", configDir)
	t.Setenv("SHENDU_TOKEN", "")
	if _, err := saveAgentConfig(agentConfig{
		Name: "precedence", BaseURL: "http://127.0.0.1:8101", Token: "stored-token",
	}); err != nil {
		t.Fatalf("save agent config: %v", err)
	}

	t.Setenv("SHENDU_URL", "http://127.0.0.1:8102")
	cfg, err := loadAgent("precedence", "")
	if err != nil {
		t.Fatalf("loadAgent with environment URL: %v", err)
	}
	if cfg.BaseURL != "http://127.0.0.1:8102" {
		t.Fatalf("environment URL did not override config: %+v", cfg)
	}

	cfg, err = loadAgent("precedence", "http://127.0.0.1:8103/")
	if err != nil {
		t.Fatalf("loadAgent with explicit URL: %v", err)
	}
	if cfg.BaseURL != "http://127.0.0.1:8103" {
		t.Fatalf("explicit URL did not override environment: %+v", cfg)
	}
}

func TestPersonalizeGuideUsesCurrentExecutable(t *testing.T) {
	guide := "运行 `shendu task list --agent codex`，再运行 `shendu task context TASK_ID --agent codex`。"
	got, err := personalizeGuide(guide)
	if err != nil {
		t.Fatalf("personalizeGuide: %v", err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	quoted, err := quotedExecutable(exe)
	if err != nil {
		t.Fatalf("quotedExecutable: %v", err)
	}
	if !strings.Contains(got, "`"+quoted+" task list --agent codex`") {
		t.Fatalf("personalized guide does not contain executable path: %s", got)
	}
	if strings.Contains(got, "`shendu task") {
		t.Fatalf("personalized guide still contains unresolved shendu command: %s", got)
	}
}

func TestDefaultDBPathUsesConfigDir(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("SHENDU_CONFIG_DIR", configDir)
	t.Setenv("SHENDU_DB", "")
	got := defaultDBPath()
	want := filepath.Join(configDir, "shendu.db")
	if got != want {
		t.Fatalf("defaultDBPath() = %q, want %q", got, want)
	}
}

func TestInstalledAdapterForUsesDetectionInsteadOfKind(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "hermes.yaml")
	t.Setenv("HERMES_CONFIG", configPath)

	result, err := installedAdapterFor(context.Background(), adapter.Detection{
		Kind:        "hermes",
		Adapter:     "process-wrapper",
		AutoInstall: false,
		ConfigPaths: []string{configPath},
	}, false, "hermes", "/tmp/shendu")
	if err != nil {
		t.Fatalf("installedAdapterFor: %v", err)
	}
	if result != nil {
		t.Fatalf("non-installable detection returned install result: %+v", result)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("non-installable detection wrote config: %v", err)
	}

	result, err = installedAdapterFor(context.Background(), adapter.Detection{
		Kind:        "generic",
		Adapter:     "hermes-hooks",
		AutoInstall: true,
		ConfigPaths: []string{configPath},
	}, true, "hermes", "/tmp/shendu")
	if err != nil {
		t.Fatalf("dry-run hermes install: %v", err)
	}
	if result == nil || result.ConfigPath != configPath || len(result.Commands) == 0 {
		t.Fatalf("unexpected dry-run install result: %+v", result)
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run install wrote config: %v", err)
	}
}

func TestAttachDryRunWritesNothing(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "config")
	projectDir := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(projectDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHENDU_CONFIG_DIR", configDir)
	t.Setenv("SHENDU_DB", filepath.Join(configDir, "shendu.db"))
	t.Setenv("SHENDU_URL", "http://127.0.0.1:1")
	t.Setenv("PATH", t.TempDir())

	if err := runAttach([]string{"--auto", "--agent", "dry-run-agent", "--kind", "generic", "--dry-run", "--cwd", projectDir}); err != nil {
		t.Fatalf("runAttach dry-run: %v", err)
	}
	entries, err := os.ReadDir(configDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read config dir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("dry-run wrote configuration files: %+v", entries)
	}
	if _, err := os.Stat(filepath.Join(configDir, "shendu.db")); !os.IsNotExist(err) {
		t.Fatalf("dry-run created database: %v", err)
	}
}

func TestInitDryRunExplicitGenericReturnsWrapperPath(t *testing.T) {
	configDir := filepath.Join(t.TempDir(), "config")
	projectDir := t.TempDir()
	t.Setenv("SHENDU_CONFIG_DIR", configDir)
	t.Setenv("SHENDU_DB", filepath.Join(configDir, "shendu.db"))
	t.Setenv("SHENDU_URL", "http://127.0.0.1:1")
	t.Setenv("SHENDU_AGENT", "")
	t.Setenv("PATH", t.TempDir())
	for _, key := range []string{
		"HERMES_HOME", "HERMES_SESSION_ID", "HERMES_PROFILE",
		"CODEX_HOME", "CODEX_SESSION_ID", "CODEX_THREAD_ID",
		"DEEPSEEK_HOME", "DEEPSEEK_SESSION_ID",
		"WORKBUDDY_HOME", "WORKBUDDY_SESSION_ID",
	} {
		t.Setenv(key, "")
	}

	output, err := captureCLIStdout(t, func() error {
		return runInit([]string{"--auto", "--agent", "generic", "--kind", "generic", "--dry-run", "--cwd", projectDir, "--json"})
	})
	if err != nil {
		t.Fatalf("runInit dry-run: %v", err)
	}
	var report initReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("decode init report: %v\n%s", err, output)
	}
	if report.Status != "wrapped_process_required" {
		t.Fatalf("status = %q, want wrapped_process_required; report=%+v", report.Status, report)
	}
	if report.Detection.AgentName != "generic" || report.Detection.Level != adapter.LevelB {
		t.Fatalf("unexpected detection: %+v", report.Detection)
	}
	if _, err := os.Stat(configDir); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote config directory: %v", err)
	}
}

func TestSkillInstallDryRunWritesNothing(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "skills", "shendu-init")
	output, err := captureCLIStdout(t, func() error {
		return runSkill([]string{"install", "--agent", "codex", "--target-dir", targetDir, "--dry-run", "--json"})
	})
	if err != nil {
		t.Fatalf("runSkill install dry-run: %v", err)
	}
	var result skill.InstallResult
	if err := json.Unmarshal([]byte(output), &result); err != nil {
		t.Fatalf("decode skill install result: %v\n%s", err, output)
	}
	if !result.DryRun || !result.Changed || result.Path != filepath.Join(targetDir, "SKILL.md") {
		t.Fatalf("unexpected skill install result: %+v", result)
	}
	if _, err := os.Stat(result.Path); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote skill file: %v", err)
	}
}

func TestInitStatusStateMachine(t *testing.T) {
	tests := []struct {
		name   string
		report attachReport
		want   string
	}{
		{
			name: "generic shell stops for identity",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "generic", Kind: "generic", Level: adapter.LevelB, Adapter: "process-wrapper",
			}},
			want: "identity_required",
		},
		{
			name: "deepseek process wrapper",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "deepseek", Kind: "deepseek", Level: adapter.LevelB, Adapter: "process-wrapper",
			}},
			want: "wrapped_process_required",
		},
		{
			name: "codex mcp manual",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "codex", Kind: "codex", Level: adapter.LevelC, Adapter: "codex-mcp",
			}},
			want: "manual_mcp_required",
		},
		{
			name: "codex hooks need trust",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "codex", Kind: "codex", Level: adapter.LevelA, Adapter: "codex-hooks",
				Evidence: []adapter.Evidence{{Capability: "hooks_trust", Available: false}},
			}},
			want: "trust_required",
		},
		{
			name: "codex hooks changed need restart",
			report: attachReport{
				Detection: adapter.Detection{
					AgentName: "codex", Kind: "codex", Level: adapter.LevelA, Adapter: "codex-hooks",
					Evidence: []adapter.Evidence{{Capability: "hooks_trust", Available: true}},
				},
				Install: &adapter.InstallResult{Changed: true},
			},
			want: "restart_required",
		},
		{
			name: "codex hooks without runtime evidence needs verification",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "codex", Kind: "codex", Level: adapter.LevelA, Adapter: "codex-hooks",
				Evidence: []adapter.Evidence{{Capability: "hooks_trust", Available: true}},
			}},
			want: "verification_required",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := initStatus(test.report); got != test.want {
				t.Fatalf("initStatus() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestStandardEventIdempotencyKeyIncludesCheckpointPayload(t *testing.T) {
	first, err := standardEventIdempotencyKey(
		"codex", "process-wrapper", "host-a", "session-a", "turn-a",
		model.AgentEventCheckpoint, map[string]any{"summary": "第一步", "progress": 10},
	)
	if err != nil {
		t.Fatalf("first key: %v", err)
	}
	replay, err := standardEventIdempotencyKey(
		"codex", "process-wrapper", "host-a", "session-a", "turn-a",
		model.AgentEventCheckpoint, map[string]any{"progress": 10, "summary": "第一步"},
	)
	if err != nil {
		t.Fatalf("replay key: %v", err)
	}
	if replay != first {
		t.Fatalf("equivalent payload keys differ: first=%s replay=%s", first, replay)
	}
	second, err := standardEventIdempotencyKey(
		"codex", "process-wrapper", "host-a", "session-a", "turn-a",
		model.AgentEventCheckpoint, map[string]any{"summary": "第二步", "progress": 20},
	)
	if err != nil {
		t.Fatalf("second key: %v", err)
	}
	if second == first {
		t.Fatalf("different checkpoint payloads share idempotency key %s", first)
	}
}

func TestSendStandardEventKeepsDistinctCheckpointsInOneExecution(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "shendu.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := st.EnsureWorkspace(ctx, "cli-test-owner", "CLI 测试神都"); err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	ts := httptest.NewServer(api.New(st, nil, "http://127.0.0.1:8787").Handler())
	t.Cleanup(ts.Close)

	connectBody := strings.NewReader(`{"name":"checkpoint-cli","kind":"test","platform":"test"}`)
	resp, err := http.Post(ts.URL+"/api/v1/agents/connect", "application/json", connectBody)
	if err != nil {
		t.Fatalf("connect agent: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("connect status = %d", resp.StatusCode)
	}
	var connected domain.AgentConnectResponse
	if err := json.NewDecoder(resp.Body).Decode(&connected); err != nil {
		t.Fatalf("decode connect: %v", err)
	}
	cfg := agentConfig{Name: connected.Agent.Name, BaseURL: ts.URL, Token: connected.Token}
	anchor := adapter.ProjectAnchor{
		CWD: "/tmp/checkpoint-project", Root: "/tmp/checkpoint-project",
		ProjectKey: "path:/tmp/checkpoint-project", Title: "检查点项目",
	}
	first := map[string]any{"project_title": "检查点项目", "summary": "第一步完成", "progress": 10}
	second := map[string]any{"project_title": "检查点项目", "summary": "第二步完成", "progress": 20}
	for _, payload := range []map[string]any{first, first, second} {
		if err := sendStandardEvent(cfg, "checkpoint-cli", "cli-test", anchor, "session-cli", "turn-cli", model.AgentEventCheckpoint, payload); err != nil {
			t.Fatalf("send checkpoint: %v", err)
		}
	}

	var eventCount, taskCount, executionCount int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM agent_events`).Scan(&eventCount); err != nil {
		t.Fatalf("count agent events: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM tasks`).Scan(&taskCount); err != nil {
		t.Fatalf("count tasks: %v", err)
	}
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM executions`).Scan(&executionCount); err != nil {
		t.Fatalf("count executions: %v", err)
	}
	if got := fmt.Sprintf("%d/%d/%d", eventCount, taskCount, executionCount); got != "2/1/1" {
		t.Fatalf("event/task/execution counts = %s, want 2/1/1", got)
	}
}

func TestResolveAgentIdentityIgnoresEmptyBrandEnvironment(t *testing.T) {
	for _, key := range []string{
		"SHENDU_AGENT", "HERMES_CONFIG", "HERMES_HOME", "HERMES_SESSION_ID",
		"CODEX_HOME", "CODEX_SESSION_ID", "CODEX_THREAD_ID",
		"DEEPSEEK_HOME", "DEEPSEEK_SESSION_ID", "WORKBUDDY_HOME", "WORKBUDDY_SESSION_ID",
		"DSH_INSTALL_DIR", "DSH_NODE_EXECUTABLE",
	} {
		t.Setenv(key, "")
	}
	identity := resolveAgentIdentity("")
	if identity.Name != "generic" || identity.Status != "unknown" {
		t.Fatalf("empty brand environment identity = %+v, want generic/unknown", identity)
	}
}

func TestResolveAgentIdentityReportsMultipleNonEmptyBrands(t *testing.T) {
	clearBrandEnvironment(t)
	t.Setenv("CODEX_HOME", "/tmp/codex-home")
	t.Setenv("HERMES_HOME", "/tmp/hermes-home")
	identity := resolveAgentIdentity("")
	if identity.Name != "generic" || identity.Status != "ambiguous" {
		t.Fatalf("multi-brand identity = %+v, want generic/ambiguous", identity)
	}
	if len(identity.Ambiguities) == 0 {
		t.Fatal("multi-brand identity did not explain ambiguity")
	}
}

func clearBrandEnvironment(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"SHENDU_AGENT", "HERMES_CONFIG", "HERMES_HOME", "HERMES_SESSION_ID", "HERMES_PROFILE",
		"CODEX_HOME", "CODEX_SESSION_ID", "CODEX_THREAD_ID",
		"DEEPSEEK_HOME", "DEEPSEEK_SESSION_ID", "WORKBUDDY_HOME", "WORKBUDDY_SESSION_ID",
		"DSH_INSTALL_DIR", "DSH_NODE_EXECUTABLE", "DSH_HOME", "DSH_PROFILE",
	} {
		t.Setenv(key, "")
	}
}

func TestResolveAgentIdentitySessionEvidenceOutranksOtherInstallMarker(t *testing.T) {
	clearBrandEnvironment(t)
	t.Setenv("HERMES_HOME", "/tmp/hermes-home")
	t.Setenv("CODEX_SESSION_ID", "session-1")
	identity := resolveAgentIdentity("")
	if identity.Name != "codex" || identity.Status != "inferred" {
		t.Fatalf("session evidence identity = %+v, want codex/inferred", identity)
	}
}

func TestResolveAgentIdentitySessionConflictStaysAmbiguous(t *testing.T) {
	clearBrandEnvironment(t)
	t.Setenv("HERMES_SESSION_ID", "hermes-session")
	t.Setenv("CODEX_THREAD_ID", "codex-session")
	identity := resolveAgentIdentity("")
	if identity.Name != "generic" || identity.Status != "ambiguous" {
		t.Fatalf("session conflict identity = %+v, want generic/ambiguous", identity)
	}
}

func TestResolveAgentIdentityExplicitWinsWithoutCapabilityProof(t *testing.T) {
	t.Setenv("SHENDU_AGENT", "hermes")
	t.Setenv("CODEX_HOME", "/tmp/codex-home")
	identity := resolveAgentIdentity("deepseek-harness")
	if identity.Name != "deepseek-harness" || identity.Status != "confirmed" {
		t.Fatalf("explicit identity = %+v, want confirmed explicit name", identity)
	}
}

func TestInitStatusRequiresFreshRuntimeObservation(t *testing.T) {
	now := time.Now().UTC()
	tests := []struct {
		name   string
		report attachReport
		want   string
	}{
		{
			name: "hermes changed config must restart",
			report: attachReport{
				Detection: adapter.Detection{AgentName: "hermes", Kind: "hermes", IdentityStatus: "confirmed", Level: adapter.LevelA, Adapter: "hermes-hooks"},
				Install:   &adapter.InstallResult{Changed: true},
			},
			want: "restart_required",
		},
		{
			name: "hermes unchanged but no runtime evidence is verification required",
			report: attachReport{
				Detection: adapter.Detection{AgentName: "hermes", Kind: "hermes", IdentityStatus: "confirmed", Level: adapter.LevelA, Adapter: "hermes-hooks"},
				Install:   &adapter.InstallResult{Changed: false},
			},
			want: "verification_required",
		},
		{
			name: "hermes fresh runtime observation is ready",
			report: attachReport{
				Detection:             adapter.Detection{AgentName: "hermes", Kind: "hermes", IdentityStatus: "confirmed", Level: adapter.LevelA, Adapter: "hermes-hooks"},
				Install:               &adapter.InstallResult{Changed: false},
				RuntimeObserved:       true,
				RuntimeSessionMatched: true,
				RuntimeObservation: &model.AgentEventRecord{
					Source:     model.AgentEventSource{Adapter: "hermes-hooks", Agent: "hermes"},
					EventType:  model.AgentEventSessionStarted,
					OccurredAt: now,
				},
			},
			want: "ready",
		},
		{
			name: "hermes fresh runtime without session match needs verification",
			report: attachReport{
				Detection:             adapter.Detection{AgentName: "hermes", Kind: "hermes", IdentityStatus: "confirmed", Level: adapter.LevelA, Adapter: "hermes-hooks"},
				Install:               &adapter.InstallResult{Changed: false},
				RuntimeObserved:       true,
				RuntimeSessionMatched: false,
			},
			want: "verification_required",
		},
		{
			name: "explicit generic keeps wrapper path",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "generic", Kind: "generic", IdentityStatus: "confirmed", Level: adapter.LevelB, Adapter: "process-wrapper",
			}},
			want: "wrapped_process_required",
		},
		{
			name: "unknown generic stops for identity",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "generic", Kind: "generic", IdentityStatus: "unknown", Level: adapter.LevelB, Adapter: "process-wrapper",
			}},
			want: "identity_required",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := initStatus(test.report); got != test.want {
				t.Fatalf("initStatus() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestInstalledAdapterForCodexMCPUsesExplicitRuntimeAndDryRun(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	controlDir := filepath.Dir(environment.configDir)
	fakeCodex := writeAttachTestExecutable(t, environment.binDir, "codex", `#!/bin/sh
CONTROL=`+"'"+controlDir+"'"+`
printf '%s\n' "$*" >> "$CONTROL/codex-calls.log"
if [ "$1" = "mcp" ] && [ "$2" = "get" ]; then
  echo "no mcp server named shendu" >&2
  exit 1
fi
if [ "$1" = "mcp" ] && [ "$2" = "add" ]; then
  exit 0
fi
exit 2
`)
	detection := adapter.Detection{
		AgentName:         "codex",
		Kind:              "codex",
		Level:             adapter.LevelC,
		Adapter:           "codex-mcp",
		RuntimeExecutable: fakeCodex,
		Evidence:          []adapter.Evidence{{Capability: "mcp_cli", Available: true, Attempted: true}},
	}
	result, err := installedAdapterFor(context.Background(), detection, true, "codex", "/opt/神都/shendu")
	if err != nil {
		t.Fatalf("dry-run installedAdapterFor: %v", err)
	}
	if result == nil || !result.Changed || len(result.Commands) == 0 {
		t.Fatalf("dry-run MCP install result = %+v", result)
	}
	data, _ := os.ReadFile(filepath.Join(controlDir, "codex-calls.log"))
	if strings.Contains(string(data), "mcp add") {
		t.Fatalf("dry-run executed codex mcp add:\n%s", data)
	}
	if _, err := installedAdapterFor(context.Background(), detection, false, "codex", "/opt/神都/shendu"); err != nil {
		t.Fatalf("non-dry-run installedAdapterFor: %v", err)
	}
	data, _ = os.ReadFile(filepath.Join(controlDir, "codex-calls.log"))
	if !strings.Contains(string(data), "mcp add") {
		t.Fatalf("non-dry-run did not execute codex mcp add:\n%s", data)
	}
}

func TestHealthRequiresShenduIdentityLocalOnlyAndProtocol(t *testing.T) {
	tests := []struct {
		name       string
		payload    string
		compatible bool
		reason     string
	}{
		{name: "wrong service", payload: `{"ok":true,"service":"other"}`, compatible: false, reason: "service_identity_mismatch"},
		{name: "legacy response", payload: `{"ok":true,"service":"shendu","version":"0.0.1","local_only":true}`, compatible: false, reason: "legacy_incompatible"},
		{name: "compatible", payload: `{"ok":true,"service":"shendu","version":"0.1.0-local","local_only":true,"protocol_version":"1"}`, compatible: true, reason: "compatible"},
		{name: "remote enabled", payload: `{"ok":true,"service":"shendu","version":"0.1.0-local","local_only":false,"protocol_version":"1"}`, compatible: false, reason: "local_only_violation"},
		{name: "new protocol", payload: `{"ok":true,"service":"shendu","version":"0.2.0","local_only":true,"protocol_version":"2"}`, compatible: false, reason: "protocol_incompatible"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(test.payload))
			}))
			defer server.Close()
			got := checkServerHealth(server.URL)
			if got.Compatible != test.compatible || got.Reason != test.reason {
				t.Fatalf("checkServerHealth = %+v, want compatible=%v reason=%q", got, test.compatible, test.reason)
			}
		})
	}
}

func TestEnsureServerRejectsWrongServiceWithHTTP200(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"service":"not-shendu"}`))
	}))
	defer server.Close()
	err := ensureServer(server.URL)
	if err == nil || !strings.Contains(err.Error(), "service_identity_mismatch") {
		t.Fatalf("ensureServer wrong service = %v, want service_identity_mismatch", err)
	}
}

func TestRunServeBindFailureDoesNotPrintStarted(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen occupied port: %v", err)
	}
	defer listener.Close()
	output, err := captureCLIStdout(t, func() error {
		return runServe([]string{
			"--addr", listener.Addr().String(),
			"--db", filepath.Join(t.TempDir(), "bind-failure.db"),
			"--backup-interval", "0",
		})
	})
	if err == nil {
		t.Fatal("runServe unexpectedly succeeded on occupied port")
	}
	if strings.Contains(output, "神都已启动") {
		t.Fatalf("runServe printed started before bind success:\n%s", output)
	}
}

func TestServiceStopRefusesUnmanagedInstance(t *testing.T) {
	t.Setenv("SHENDU_CONFIG_DIR", t.TempDir())
	err := runService([]string{"stop", "--url", "http://127.0.0.1:1", "--json"})
	if err == nil || !strings.Contains(err.Error(), "unmanaged") {
		t.Fatalf("service stop unmanaged = %v, want unmanaged refusal", err)
	}
}

func TestRunSubcommandHelpSucceeds(t *testing.T) {
	for _, args := range [][]string{{"init", "--help"}, {"service", "status", "--help"}, {"skill", "install", "--help"}} {
		if code := Run(args); code != 0 {
			t.Fatalf("Run(%v) exit code = %d, want 0 for help", args, code)
		}
	}
}

func TestAttachNoStartRejectsWrongServiceBeforeConnect(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	requestedConnect := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/agents/connect" {
			requestedConnect = true
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"service":"other"}`))
	}))
	defer server.Close()
	_, _, err := runAttachJSON(t,
		"--auto", "--agent", "wrong-service-agent", "--kind", "generic",
		"--url", server.URL, "--no-start", "--json", "--cwd", environment.projectDir,
	)
	if err == nil || !strings.Contains(err.Error(), "service_identity_mismatch") {
		t.Fatalf("runAttach no-start wrong service = %v, want service_identity_mismatch", err)
	}
	if requestedConnect {
		t.Fatal("attach attempted to connect credentials to wrong service")
	}
}

func TestInstalledAdapterForDoesNotWriteCodexMCPWithAmbiguousRuntime(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	controlDir := filepath.Dir(environment.configDir)
	fakeCodex := writeAttachTestExecutable(t, environment.binDir, "codex", `#!/bin/sh
CONTROL=`+"'"+controlDir+"'"+`
printf '%s\n' "$*" >> "$CONTROL/codex-calls.log"
if [ "$1" = "mcp" ] && [ "$2" = "get" ]; then
  echo "no mcp server named shendu" >&2
  exit 1
fi
if [ "$1" = "mcp" ] && [ "$2" = "add" ]; then
  exit 0
fi
exit 2
`)
	detection := adapter.Detection{
		AgentName:         "codex",
		Kind:              "codex",
		Level:             adapter.LevelC,
		Adapter:           "codex-mcp",
		RuntimeExecutable: fakeCodex,
		Ambiguities:       []string{"multiple Codex runtimes"},
		Evidence:          []adapter.Evidence{{Capability: "mcp_cli", Available: true, Attempted: true}},
	}
	result, err := installedAdapterFor(context.Background(), detection, false, "codex", "/opt/shendu")
	if err != nil {
		t.Fatalf("ambiguous installedAdapterFor: %v", err)
	}
	if result != nil {
		t.Fatalf("ambiguous runtime was auto-installed: %+v", result)
	}
	calls, _ := os.ReadFile(filepath.Join(controlDir, "codex-calls.log"))
	if strings.Contains(string(calls), "mcp add") || strings.Contains(string(calls), "mcp get") {
		t.Fatalf("ambiguous runtime executed MCP mutation/probe: %s", calls)
	}

	preview, err := installedAdapterFor(context.Background(), detection, true, "codex", "/opt/shendu")
	if err != nil {
		t.Fatalf("ambiguous dry-run preview: %v", err)
	}
	if preview == nil || !preview.Changed {
		t.Fatalf("dry-run should still preview explicit selection command: %+v", preview)
	}
}
