package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/RayLSun/shendu/internal/testutil"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/RayLSun/shendu/internal/adapter"
	"github.com/RayLSun/shendu/internal/api"
	"github.com/RayLSun/shendu/internal/store"
	"gopkg.in/yaml.v3"
)

type attachTestEnvironment struct {
	configDir    string
	projectDir   string
	binDir       string
	dbPath       string
	hermesConfig string
}

func setupAttachTestEnvironment(t *testing.T) attachTestEnvironment {
	t.Helper()
	root := t.TempDir()
	environment := attachTestEnvironment{
		configDir:    filepath.Join(root, "config"),
		projectDir:   filepath.Join(root, "project"),
		binDir:       filepath.Join(root, "bin"),
		dbPath:       filepath.Join(root, "config", "shendu.db"),
		hermesConfig: filepath.Join(root, "hermes", "config.yaml"),
	}
	for _, directory := range []string{environment.projectDir, environment.binDir} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatalf("create test directory: %v", err)
		}
	}
	projectConfigDir := filepath.Join(environment.projectDir, ".shendu")
	if err := os.MkdirAll(projectConfigDir, 0o700); err != nil {
		t.Fatalf("create project config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(projectConfigDir, "project.json"), []byte(`{"project_key":"test:attach-e2e","title":"统一接入验收"}`), 0o600); err != nil {
		t.Fatalf("write project config: %v", err)
	}

	t.Setenv("SHENDU_CONFIG_DIR", environment.configDir)
	t.Setenv("SHENDU_DB", environment.dbPath)
	t.Setenv("SHENDU_TOKEN", "")
	t.Setenv("SHENDU_AGENT", "")
	t.Setenv("HERMES_CONFIG", environment.hermesConfig)
	for _, key := range []string{
		"HERMES_HOME", "HERMES_SESSION_ID", "HERMES_PROFILE",
		"CODEX_HOME", "CODEX_SESSION_ID", "CODEX_THREAD_ID",
		"DEEPSEEK_HOME", "DEEPSEEK_SESSION_ID",
		"WORKBUDDY_HOME", "WORKBUDDY_SESSION_ID",
	} {
		t.Setenv(key, "")
	}
	// Standing instructions land in HERMES_HOME/SOUL.md; keep them out of the
	// developer's real Hermes directory.
	t.Setenv("HERMES_HOME", filepath.Join(root, "hermes-home"))
	t.Setenv("CODEX_HOME", filepath.Join(root, "codex-home"))
	t.Setenv("PATH", environment.binDir+string(os.PathListSeparator)+"/usr/bin"+string(os.PathListSeparator)+"/bin")
	return environment
}

func newAttachTestServer(t *testing.T, wrap func(http.Handler) http.Handler) (*store.Store, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "shendu.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate test store: %v", err)
	}
	if _, err := st.EnsureWorkspace(ctx, "attach-e2e-owner", "统一接入测试神都"); err != nil {
		t.Fatalf("ensure test workspace: %v", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen for test server: %v", err)
	}
	baseURL := "http://" + listener.Addr().String()
	var handler http.Handler = api.New(st, nil, baseURL).Handler()
	if wrap != nil {
		handler = wrap(handler)
	}
	server := &http.Server{Handler: handler}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		_ = server.Shutdown(context.Background())
		serveErr := <-done
		if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			t.Errorf("test server stopped: %v", serveErr)
		}
	})
	return st, baseURL
}

func writeAttachTestExecutable(t *testing.T, directory, name, script string) string {
	t.Helper()
	return testutil.WriteShellExecutable(t, directory, name, script)
}

func fakeHermesExecutable(t *testing.T, directory string) string {
	t.Helper()
	return writeAttachTestExecutable(t, directory, "hermes", `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "hermes-fake 1.0"
  exit 0
fi
if [ "$1" = "hooks" ] && [ "$2" = "--help" ]; then
  printf "Hermes hooks\nCommands:\n  doctor  inspect hooks\n  install install hooks\n"
  exit 0
fi
exit 0
`)
}

func fakeMCPAgentExecutable(t *testing.T, directory, name string) string {
	t.Helper()
	return writeAttachTestExecutable(t, directory, name, `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "fake-agent 1.0"
  exit 0
fi
if [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then
  printf 'MCP commands\n  add Add a server\n  remove Remove a server\n  list List servers\n  get Get a server\n'
  exit 0
fi
exit 2
`)
}

func fakeCodexExecutable(t *testing.T, environment attachTestEnvironment, hooksSupported bool) string {
	t.Helper()
	controlDir := filepath.Dir(environment.configDir)
	support := "0"
	if hooksSupported {
		support = "1"
	}
	script := fmt.Sprintf(`#!/bin/sh
CONTROL=%q
printf 'codex %s\n' "$*" >> "$CONTROL/codex-calls.log"
if [ "$1" = "--version" ]; then
  echo "codex-fake 1.0"
  exit 0
fi
if [ "$1" = "features" ] && [ "$2" = "list" ]; then
  if [ "%s" = "1" ]; then
    printf 'hooks                                stable             true\n'
    exit 0
  fi
  printf 'hooks                                under development  false\n'
  exit 1
fi
exit 2
`, controlDir, "%s", support)
	return writeAttachTestExecutable(t, environment.binDir, "codex", script)
}

func captureCLIStdout(t *testing.T, run func() error) (string, error) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stdout pipe: %v", err)
	}
	original := os.Stdout
	os.Stdout = writer
	defer func() { os.Stdout = original }()
	// Drain concurrently: a report larger than the pipe buffer (4 KiB on
	// Windows) would otherwise block the writer forever.
	var buffered bytes.Buffer
	readDone := make(chan error, 1)
	go func() { _, err := io.Copy(&buffered, reader); readDone <- err }()
	runErr := run()
	if err := writer.Close(); err != nil {
		t.Fatalf("close stdout writer: %v", err)
	}
	readErr := <-readDone
	_ = reader.Close()
	data := buffered.Bytes()
	if readErr != nil {
		t.Fatalf("read captured stdout: %v", readErr)
	}
	return string(data), runErr
}

func runAttachJSON(t *testing.T, args ...string) (attachReport, string, error) {
	t.Helper()
	output, err := captureCLIStdout(t, func() error { return runAttach(args) })
	var report attachReport
	if output != "" {
		if decodeErr := json.Unmarshal([]byte(output), &report); decodeErr != nil {
			t.Fatalf("decode attach JSON: %v\n%s", decodeErr, output)
		}
	}
	return report, output, err
}

func countAttachTestRows(t *testing.T, st *store.Store, table string) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&count); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}

func assertAttachTestCounts(t *testing.T, st *store.Store, wantAgents, wantSessions, wantEvents, wantTasks, wantExecutions int) {
	t.Helper()
	got := fmt.Sprintf("%d/%d/%d/%d/%d",
		countAttachTestRows(t, st, "agents"),
		countAttachTestRows(t, st, "agent_sessions"),
		countAttachTestRows(t, st, "agent_events"),
		countAttachTestRows(t, st, "tasks"),
		countAttachTestRows(t, st, "executions"),
	)
	want := fmt.Sprintf("%d/%d/%d/%d/%d", wantAgents, wantSessions, wantEvents, wantTasks, wantExecutions)
	if got != want {
		t.Fatalf("agents/sessions/events/tasks/executions = %s, want %s", got, want)
	}
}

func findEvidence(detection adapter.Detection, capability string) (adapter.Evidence, bool) {
	for _, evidence := range detection.Evidence {
		if evidence.Capability == capability {
			return evidence, true
		}
	}
	return adapter.Evidence{}, false
}

func TestAttachDryRunAgainstLiveServerWritesNothing(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	fakeHermesExecutable(t, environment.binDir)
	st, baseURL := newAttachTestServer(t, nil)

	report, output, err := runAttachJSON(t,
		"--auto", "--agent", "hermes-test", "--kind", "hermes",
		"--url", baseURL, "--no-start", "--dry-run", "--json", "--cwd", environment.projectDir,
	)
	if err != nil {
		t.Fatalf("runAttach dry-run: %v\n%s", err, output)
	}
	if !report.ServerReachable {
		t.Fatalf("live test server was not reported reachable: %+v", report)
	}
	if report.Detection.Level != adapter.LevelA || report.Detection.Adapter != "hermes-hooks" {
		t.Fatalf("unexpected detection: %+v", report.Detection)
	}
	if report.Install == nil || !report.Install.Changed {
		t.Fatalf("dry-run did not preview the required Hermes install: %+v", report.Install)
	}
	if _, err := os.Stat(environment.hermesConfig); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote Hermes config: %v", err)
	}
	if _, err := os.Stat(agentConfigPath("hermes-test")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote an Agent credential: %v", err)
	}
	assertAttachTestCounts(t, st, 0, 0, 0, 0, 0)
}

func TestAttachHermesHooksAreInstalledIdempotentlyAndPreserveUserConfig(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	fakeHermesExecutable(t, environment.binDir)
	if err := os.MkdirAll(filepath.Dir(environment.hermesConfig), 0o700); err != nil {
		t.Fatal(err)
	}
	initialConfig := `model: keep-this-model
custom_setting:
  enabled: true
hooks:
  on_session_start:
    - command: user-session-start
      timeout: 15
  on_session_end:
    - command: user-session-end
      timeout: 15
`
	if err := os.WriteFile(environment.hermesConfig, []byte(initialConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	st, baseURL := newAttachTestServer(t, nil)

	args := []string{
		"--auto", "--agent", "hermes-test", "--kind", "hermes",
		"--url", baseURL, "--no-start", "--json", "--cwd", environment.projectDir,
	}
	first, firstOutput, err := runAttachJSON(t, args...)
	if err != nil {
		t.Fatalf("first runAttach: %v\n%s", err, firstOutput)
	}
	if first.Install == nil || !first.Install.Changed || first.Install.BackupPath == "" {
		t.Fatalf("first install did not change config with a backup: %+v", first.Install)
	}
	firstConfig, err := os.ReadFile(environment.hermesConfig)
	if err != nil {
		t.Fatalf("read first installed config: %v", err)
	}
	var installed struct {
		Model string `yaml:"model"`
		Hooks map[string][]struct {
			Command string `yaml:"command"`
			Timeout int    `yaml:"timeout"`
		} `yaml:"hooks"`
	}
	if err := yaml.Unmarshal(firstConfig, &installed); err != nil {
		t.Fatalf("parse installed Hermes config: %v", err)
	}
	if installed.Model != "keep-this-model" {
		t.Fatalf("unknown top-level config was not preserved: %+v", installed)
	}
	if len(installed.Hooks["on_session_start"]) != 2 {
		t.Fatalf("on_session_start hooks = %+v, want user + managed", installed.Hooks["on_session_start"])
	}
	if len(installed.Hooks["pre_llm_call"]) != 1 || len(installed.Hooks["post_llm_call"]) != 1 {
		t.Fatalf("managed turn hooks missing: %+v", installed.Hooks)
	}
	for hook, want := range map[string]string{
		"on_session_start": "--event on_session_start",
		"pre_llm_call":     "--event pre_llm_call",
		"post_llm_call":    "--event post_llm_call",
	} {
		found := false
		for _, command := range installed.Hooks[hook] {
			if strings.Contains(command.Command, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("hook %s commands = %+v, want %q", hook, installed.Hooks[hook], want)
		}
	}
	if len(installed.Hooks["on_session_end"]) != 1 || installed.Hooks["on_session_end"][0].Command != "user-session-end" {
		t.Fatalf("user on_session_end hook was not preserved: %+v", installed.Hooks["on_session_end"])
	}
	backups, err := filepath.Glob(environment.hermesConfig + ".shendu-backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup files = %v, err=%v, want exactly one", backups, err)
	}

	second, secondOutput, err := runAttachJSON(t, args...)
	if err != nil {
		t.Fatalf("second runAttach: %v\n%s", err, secondOutput)
	}
	if second.Install == nil || second.Install.Changed || second.Install.BackupPath != "" {
		t.Fatalf("second install was not idempotent: %+v", second.Install)
	}
	secondConfig, err := os.ReadFile(environment.hermesConfig)
	if err != nil {
		t.Fatalf("read second installed config: %v", err)
	}
	if string(secondConfig) != string(firstConfig) {
		t.Fatalf("idempotent attach rewrote Hermes config:\nfirst:\n%s\nsecond:\n%s", firstConfig, secondConfig)
	}
	backups, err = filepath.Glob(environment.hermesConfig + ".shendu-backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("backup files after replay = %v, err=%v, want one", backups, err)
	}
	assertAttachTestCounts(t, st, 1, 1, 2, 0, 0)
}

func TestAttachUnknownMCPAgentRemainsManualAndDoesNotCreateBuilding(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	fakeMCPAgentExecutable(t, environment.binDir, "unknown-agent")
	st, baseURL := newAttachTestServer(t, nil)

	report, output, err := runAttachJSON(t,
		"--auto", "--agent", "unknown-agent", "--kind", "generic",
		"--url", baseURL, "--no-start", "--json", "--cwd", environment.projectDir,
	)
	if err != nil {
		t.Fatalf("runAttach generic MCP: %v\n%s", err, output)
	}
	if report.Detection.Level != adapter.LevelC || report.Detection.Adapter != "agent-mcp-manual" {
		t.Fatalf("unknown MCP Agent did not stay manual: %+v", report.Detection)
	}
	if report.Detection.AutoInstall || report.Install != nil {
		t.Fatalf("unknown MCP Agent was auto-modified: detection=%+v install=%+v", report.Detection, report.Install)
	}
	evidence, found := findEvidence(report.Detection, "native_mcp")
	if !found || !evidence.Available {
		t.Fatalf("positive MCP evidence missing: %+v", report.Detection.Evidence)
	}
	assertAttachTestCounts(t, st, 1, 1, 2, 0, 0)
}

func TestAttachCodexRequiresStableHooksEvidence(t *testing.T) {
	tests := []struct {
		name           string
		hooksSupported bool
		wantAuto       bool
		wantInstalled  bool
	}{
		{name: "hooks not stable", hooksSupported: false, wantAuto: false, wantInstalled: false},
		{name: "hooks stable", hooksSupported: true, wantAuto: true, wantInstalled: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			environment := setupAttachTestEnvironment(t)
			explicitCodex := fakeCodexExecutable(t, environment, test.hooksSupported)
			st, baseURL := newAttachTestServer(t, nil)

			report, output, err := runAttachJSON(t,
				"--auto", "--agent", "codex", "--kind", "codex", "--executable", explicitCodex,
				"--url", baseURL, "--no-start", "--json", "--cwd", environment.projectDir,
			)
			if err != nil {
				t.Fatalf("runAttach codex: %v\n%s", err, output)
			}
			if report.Detection.AutoInstall != test.wantAuto {
				t.Fatalf("auto install = %v, want %v; detection=%+v", report.Detection.AutoInstall, test.wantAuto, report.Detection)
			}
			hooksPath := adapter.CodexHooksPath()
			_, statErr := os.Stat(hooksPath)
			installed := statErr == nil
			if installed != test.wantInstalled {
				t.Fatalf("Codex hooks installed=%v, want %v (stat err=%v)", installed, test.wantInstalled, statErr)
			}
			if test.hooksSupported {
				if report.Install == nil || !report.Install.Changed {
					t.Fatalf("verified Codex hooks capability was not installed: %+v", report.Install)
				}
				installedHooks, readErr := os.ReadFile(hooksPath)
				if readErr != nil {
					t.Fatalf("read installed Codex hooks: %v", readErr)
				}
				if !strings.Contains(string(installedHooks), "--managed-by shendu") {
					t.Fatalf("installed Codex hooks missing managed marker:\n%s", installedHooks)
				}
			} else if report.Install != nil {
				t.Fatalf("Codex was modified without stable hooks evidence: %+v", report.Install)
			}
			assertAttachTestCounts(t, st, 1, 1, 2, 0, 0)
		})
	}
}

func TestAttachEventFailureDoesNotWriteHostConfiguration(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	fakeHermesExecutable(t, environment.binDir)
	st, baseURL := newAttachTestServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/agent-events" {
				http.Error(w, "simulated event write failure", http.StatusServiceUnavailable)
				return
			}
			next.ServeHTTP(w, r)
		})
	})

	_, output, err := runAttachJSON(t,
		"--auto", "--agent", "hermes-test", "--kind", "hermes",
		"--url", baseURL, "--no-start", "--json", "--cwd", environment.projectDir,
	)
	if err == nil || !strings.Contains(err.Error(), "verify agent event path") {
		t.Fatalf("runAttach event failure = %v, want verification error\n%s", err, output)
	}
	if _, statErr := os.Stat(environment.hermesConfig); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("failed attach wrote Hermes config: %v", statErr)
	}
	if _, statErr := os.Stat(agentConfigPath("hermes-test")); statErr != nil {
		t.Fatalf("failed attach should retain the credential used for diagnosis: %v", statErr)
	}
	assertAttachTestCounts(t, st, 1, 0, 0, 0, 0)
}

func TestDoctorReportsVerifiedCapabilityEvidence(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	fakeMCPAgentExecutable(t, environment.binDir, "unknown-agent")
	_, baseURL := newAttachTestServer(t, nil)

	output, err := captureCLIStdout(t, func() error {
		return runDoctor([]string{"--agent", "unknown-agent", "--kind", "generic", "--url", baseURL, "--json"})
	})
	if err != nil {
		t.Fatalf("runDoctor: %v", err)
	}
	var report struct {
		Detection adapter.Detection `json:"detection"`
	}
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("decode doctor JSON: %v\n%s", err, output)
	}
	if report.Detection.Level != adapter.LevelC || report.Detection.Adapter != "agent-mcp-manual" {
		t.Fatalf("unexpected doctor detection: %+v", report.Detection)
	}
	evidence, found := findEvidence(report.Detection, "native_mcp")
	if !found || !evidence.Available || !strings.Contains(evidence.Detail, "mcp --help") {
		t.Fatalf("doctor did not report verifiable MCP evidence: %+v", report.Detection.Evidence)
	}
	if _, found := findEvidence(report.Detection, "shell"); !found {
		t.Fatalf("doctor did not report shell capability: %+v", report.Detection.Evidence)
	}
}

func TestInitNonDryExplicitGenericVerifiesWritePathAndKeepsWrapperPath(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	st, baseURL := newAttachTestServer(t, nil)

	output, err := captureCLIStdout(t, func() error {
		return runInit([]string{
			"--auto", "--agent", "generic", "--kind", "generic",
			"--url", baseURL, "--no-start", "--json", "--cwd", environment.projectDir,
		})
	})
	if err != nil {
		t.Fatalf("runInit: %v\n%s", err, output)
	}
	var report initReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("decode init JSON: %v\n%s", err, output)
	}
	if report.Status != "wrapped_process_required" {
		t.Fatalf("status = %q, want wrapped_process_required", report.Status)
	}
	if !report.ServerReachable || !report.Doctor.Authenticated || !report.Doctor.CredentialFound {
		t.Fatalf("init did not verify write path: %+v", report.Doctor)
	}
	assertAttachTestCounts(t, st, 1, 1, 2, 0, 0)
}

func TestAttachDryRunSkipsCodexAppServerTrustProbe(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	explicitCodex := fakeCodexExecutable(t, environment, true)
	_, baseURL := newAttachTestServer(t, nil)

	report, output, err := runAttachJSON(t,
		"--auto", "--agent", "codex", "--kind", "codex", "--executable", explicitCodex,
		"--url", baseURL, "--no-start", "--dry-run", "--json", "--cwd", environment.projectDir,
	)
	if err != nil {
		t.Fatalf("runAttach dry-run: %v\n%s", err, output)
	}
	if report.Install == nil || !report.Install.Changed {
		t.Fatalf("dry-run did not preview Codex hooks install: %+v", report.Install)
	}
	trustEvidence, found := findEvidence(report.Detection, "hooks_trust")
	if !found {
		t.Fatalf("missing trust evidence: %+v", report.Detection.Evidence)
	}
	if trustEvidence.Attempted || trustEvidence.Stage != "hooks_trust_probe" || !strings.Contains(trustEvidence.Detail, "dry-run") {
		t.Fatalf("dry-run trust evidence = %+v, want deferred non-attempt", trustEvidence)
	}
	calls, err := os.ReadFile(filepath.Join(filepath.Dir(environment.configDir), "codex-calls.log"))
	if err != nil {
		t.Fatalf("read fake Codex calls: %v", err)
	}
	if strings.Contains(string(calls), "app-server") {
		t.Fatalf("dry-run invoked Codex app-server:\n%s", calls)
	}
	if _, err := os.Stat(adapter.CodexHooksPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote Codex hooks: %v", err)
	}
	if _, err := os.Stat(agentConfigPath("codex")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run wrote Shendu credential: %v", err)
	}
}

func TestInitDryRunSkipsCodexAppServerTrustProbe(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	explicitCodex := fakeCodexExecutable(t, environment, true)
	output, err := captureCLIStdout(t, func() error {
		return runInit([]string{
			"--auto", "--agent", "codex", "--kind", "codex", "--executable", explicitCodex,
			"--url", "http://127.0.0.1:1", "--no-start", "--dry-run", "--json", "--cwd", environment.projectDir,
		})
	})
	if err != nil {
		t.Fatalf("runInit dry-run: %v\n%s", err, output)
	}
	calls, err := os.ReadFile(filepath.Join(filepath.Dir(environment.configDir), "codex-calls.log"))
	if err != nil {
		t.Fatalf("read fake Codex calls: %v", err)
	}
	if strings.Contains(string(calls), "app-server") {
		t.Fatalf("init dry-run invoked Codex app-server:\n%s", calls)
	}
	var report initReport
	if err := json.Unmarshal([]byte(output), &report); err != nil {
		t.Fatalf("decode init dry-run report: %v", err)
	}
	if report.Verification.AdapterConfigured {
		t.Fatal("dry-run reported adapter as configured")
	}
}

// shellExitZeroCommand is a process that exits 0 on the test host.
func shellExitZeroCommand() []string {
	if runtime.GOOS == "windows" {
		// The e2e PATH is replaced, so resolve cmd.exe through COMSPEC.
		return []string{os.Getenv("COMSPEC"), "/c", "exit 0"}
	}
	return []string{"/bin/sh", "-c", "exit 0"}
}

func TestWrapperEmitsProcessLevelEventsAndIsNotARealHostTurn(t *testing.T) {
	environment := setupAttachTestEnvironment(t)
	st, baseURL := newAttachTestServer(t, nil)
	exitZero := shellExitZeroCommand()
	err := runAgentProcess([]string{
		"--agent", "wrapper-matrix", "--kind", "generic", "--name", "Wrapper 矩阵",
		"--url", baseURL, "--no-start", "--cwd", environment.projectDir,
		"--", exitZero[0], exitZero[1], exitZero[2],
	})
	if err != nil {
		t.Fatalf("runAgentProcess: %v", err)
	}
	rows, err := st.DB().Query(`SELECT event_type, source FROM agent_events ORDER BY occurred_at ASC`)
	if err != nil {
		t.Fatalf("query wrapper events: %v", err)
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var eventType, source string
		if err := rows.Scan(&eventType, &source); err != nil {
			t.Fatalf("scan wrapper event: %v", err)
		}
		seen[eventType] = true
		if !strings.Contains(source, `"adapter":"process-wrapper"`) {
			t.Fatalf("wrapper event source = %s", source)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("wrapper rows: %v", err)
	}
	for _, eventType := range []string{"session.started", "turn.started", "turn.completed", "session.ended"} {
		if !seen[eventType] {
			t.Fatalf("missing wrapper process event %s; seen=%v", eventType, seen)
		}
	}
}
