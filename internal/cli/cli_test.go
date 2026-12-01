package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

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

func TestInitDryRunGenericReturnsIdentityRequired(t *testing.T) {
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
	if report.Status != "identity_required" {
		t.Fatalf("status = %q, want identity_required; report=%+v", report.Status, report)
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
			name: "codex hooks ready",
			report: attachReport{Detection: adapter.Detection{
				AgentName: "codex", Kind: "codex", Level: adapter.LevelA, Adapter: "codex-hooks",
				Evidence: []adapter.Evidence{{Capability: "hooks_trust", Available: true}},
			}},
			want: "ready",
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
