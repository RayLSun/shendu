package cli

import (
	"encoding/json"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RayLSun/shendu/internal/domain"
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
	got := personalizeGuide(guide)
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if !strings.Contains(got, "`"+quotedExecutable(exe)+" task list --agent codex`") {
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
