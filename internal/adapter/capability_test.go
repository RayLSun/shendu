package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestValidateAgentName(t *testing.T) {
	valid := []string{"codex", "hermes", "deepseek-harness", "workbuddy.local", "Agent_01"}
	for _, name := range valid {
		if err := ValidateAgentName(name); err != nil {
			t.Errorf("ValidateAgentName(%q) = %v", name, err)
		}
	}

	invalid := []string{"", "agent/name", "../agent", "agent name", "代理", strings.Repeat("a", 65)}
	for _, name := range invalid {
		if err := ValidateAgentName(name); err == nil {
			t.Errorf("ValidateAgentName(%q) unexpectedly succeeded", name)
		}
	}
}

func TestShellQuoteForOS(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		goos    string
		want    string
		wantErr string
	}{
		{name: "posix simple", value: "/usr/local/bin/shendu", goos: "darwin", want: "'/usr/local/bin/shendu'"},
		{name: "posix spaces", value: "/Users/ray sun/shendu", goos: "linux", want: "'/Users/ray sun/shendu'"},
		{name: "posix quote", value: "/tmp/it's-shendu", goos: "linux", want: `'/tmp/it'"'"'s-shendu'`},
		{name: "windows simple", value: `C:\Tools\shendu.exe`, goos: "windows", want: `C:\Tools\shendu.exe`},
		{name: "windows spaces", value: `C:\Program Files\shendu.exe`, goos: "windows", want: `"C:\Program Files\shendu.exe"`},
		{name: "nul", value: "shendu\x00bad", goos: "linux", wantErr: "NUL"},
		{name: "line feed", value: "shendu\nbad", goos: "linux", wantErr: "newline"},
		{name: "carriage return", value: "shendu\rbad", goos: "windows", wantErr: "newline"},
		{name: "windows double quote", value: `C:\Program "Files"\shendu.exe`, goos: "windows", wantErr: "double quote"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := shellQuoteForOS(test.value, test.goos)
			if test.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), test.wantErr) {
					t.Fatalf("shellQuoteForOS(%q, %q) error = %v, want containing %q", test.value, test.goos, err, test.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("shellQuoteForOS(%q, %q): %v", test.value, test.goos, err)
			}
			if got != test.want {
				t.Fatalf("shellQuoteForOS(%q, %q) = %q, want %q", test.value, test.goos, got, test.want)
			}
		})
	}
}

func TestDetectWithSignalsRequiresCapabilityEvidence(t *testing.T) {
	t.Setenv("HERMES_CONFIG", t.TempDir()+"/hermes.yaml")
	tests := []struct {
		name              string
		agent             string
		kind              string
		signals           capabilitySignals
		wantLevel         Level
		wantAdapter       string
		wantAutoInstall   bool
		wantCapability    string
		wantCapabilityVal bool
	}{
		{
			name:  "hermes name without executable or runtime stays B",
			agent: "my-hermes", kind: "hermes",
			wantLevel: LevelB, wantAdapter: "process-wrapper", wantAutoInstall: false,
			wantCapability: "hooks", wantCapabilityVal: false,
		},
		{
			name:  "hermes executable upgrades to A",
			agent: "my-hermes", kind: "hermes",
			signals:   capabilitySignals{BinaryPath: "/opt/hermes", BinarySource: "PATH", Version: "hermes 1.0"},
			wantLevel: LevelA, wantAdapter: "hermes-hooks", wantAutoInstall: true,
			wantCapability: "hooks", wantCapabilityVal: true,
		},
		{
			name:  "hermes runtime upgrades to A",
			agent: "my-hermes", kind: "hermes",
			signals:   capabilitySignals{HermesRuntime: true},
			wantLevel: LevelA, wantAdapter: "hermes-hooks", wantAutoInstall: true,
			wantCapability: "hooks", wantCapabilityVal: true,
		},
		{
			name:  "codex without MCP CLI stays C but cannot auto install",
			agent: "codex", kind: "codex",
			wantLevel: LevelC, wantAdapter: "codex-mcp", wantAutoInstall: false,
			wantCapability: "mcp_cli", wantCapabilityVal: false,
		},
		{
			name:  "codex MCP CLI alone remains manual",
			agent: "codex", kind: "codex",
			signals:   capabilitySignals{BinaryPath: "/opt/codex", BinarySource: "PATH", Version: "codex 1.0", MCPCLI: true, MCPCLIDetail: "codex mcp --help"},
			wantLevel: LevelC, wantAdapter: "codex-mcp", wantAutoInstall: false,
			wantCapability: "mcp_cli", wantCapabilityVal: true,
		},
		{
			name:  "codex stable hooks enable auto install",
			agent: "codex", kind: "codex",
			signals:   capabilitySignals{BinaryPath: "/opt/codex", BinarySource: "PATH", Version: "codex 1.0", CodexHooks: true, CodexHooksDetail: "codex features list: hooks stable=true"},
			wantLevel: LevelA, wantAdapter: "codex-hooks", wantAutoInstall: true,
			wantCapability: "hooks", wantCapabilityVal: true,
		},
		{
			name:  "generic without MCP CLI stays B",
			agent: "unknown-agent", kind: "generic",
			wantLevel: LevelB, wantAdapter: "process-wrapper", wantAutoInstall: false,
			wantCapability: "native_mcp", wantCapabilityVal: false,
		},
		{
			name:  "generic MCP CLI is C but remains manual",
			agent: "unknown-agent", kind: "generic",
			signals:   capabilitySignals{BinaryPath: "/opt/unknown-agent", BinarySource: "PATH", MCPCLI: true, MCPCLIDetail: "unknown-agent mcp --help"},
			wantLevel: LevelC, wantAdapter: "agent-mcp-manual", wantAutoInstall: false,
			wantCapability: "native_mcp", wantCapabilityVal: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := detectWithSignals(test.agent, test.kind, test.signals)
			if got.Level != test.wantLevel {
				t.Fatalf("level = %s, want %s", got.Level, test.wantLevel)
			}
			if got.Adapter != test.wantAdapter {
				t.Fatalf("adapter = %q, want %q", got.Adapter, test.wantAdapter)
			}
			if got.AutoInstall != test.wantAutoInstall {
				t.Fatalf("auto install = %v, want %v", got.AutoInstall, test.wantAutoInstall)
			}
			found := false
			for _, evidence := range got.Evidence {
				if evidence.Capability != test.wantCapability {
					continue
				}
				found = true
				if evidence.Available != test.wantCapabilityVal {
					t.Fatalf("evidence %s available = %v, want %v", test.wantCapability, evidence.Available, test.wantCapabilityVal)
				}
			}
			if !found {
				t.Fatalf("evidence for %s not found: %+v", test.wantCapability, got.Evidence)
			}
		})
	}
}

func TestCodexHookRuntimeVerified(t *testing.T) {
	tests := []struct {
		version string
		want    bool
	}{
		{version: "codex-cli 0.139.0", want: false},
		{version: "codex-cli 0.170.0", want: false},
		{version: "codex-cli 0.171.0-alpha.12", want: false},
		{version: "codex-cli 0.171.0-alpha.13", want: true},
		{version: "codex-cli 0.172.0", want: true},
	}
	for _, test := range tests {
		if got := codexHookRuntimeVerified(test.version); got != test.want {
			t.Errorf("codexHookRuntimeVerified(%q) = %v, want %v", test.version, got, test.want)
		}
	}
}

func TestCodexStableDeclarationBelowTestedRuntimeStaysC(t *testing.T) {
	detection := detectWithSignals("codex", "codex", capabilitySignals{
		BinaryPath: "/opt/codex",
		Version:    "codex-cli 0.139.0",
		CodexHooks: false,
	})
	if detection.Level != LevelC || detection.Adapter != "codex-mcp" || detection.AutoInstall {
		t.Fatalf("detection = %+v, want non-installing C-level Codex fallback", detection)
	}
}

func TestNormalizeKindUsesNameOnlyForRouting(t *testing.T) {
	tests := map[string]string{
		"hermes":             "hermes",
		"my-codex-runner":    "codex",
		"deepseek-harness":   "deepseek",
		"workbuddy.desktop":  "workbuddy",
		"some-other-agent":   "generic",
		"explicit-kind-wins": "generic",
	}
	for name, want := range tests {
		if got := NormalizeKind("", name); got != want {
			t.Errorf("NormalizeKind(%q) = %q, want %q", name, got, want)
		}
	}
	if got := NormalizeKind("custom", "codex"); got != "custom" {
		t.Fatalf("explicit kind = %q, want custom", got)
	}
}

func TestIsMCPManagementHelpRequiresManagementCommands(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   bool
	}{
		{
			name:   "real management help",
			output: "Codex MCP\nCommands:\n  add     Add a server\n  remove  Remove a server\n  list    List servers\n  get     Get a server",
			want:   true,
		},
		{
			name:   "full protocol name",
			output: "Model Context Protocol\nadd remove list get",
			want:   true,
		},
		{
			name:   "bare MCP mention",
			output: "This command configures MCP.",
			want:   false,
		},
		{
			name:   "no get command",
			output: "MCP commands: add remove list",
			want:   false,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isMCPManagementHelp(test.output); got != test.want {
				t.Fatalf("isMCPManagementHelp(%q) = %v, want %v", test.output, got, test.want)
			}
		})
	}
}

func writeProbeExecutable(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatalf("write probe executable: %v", err)
	}
	return path
}

func TestProbeCapabilitySignalsRequiresSuccessfulManagementHelp(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeProbeExecutable(t, dir, "fake-mcp-positive", `
if [ "$1" = "--version" ]; then echo "fake agent 1.0"; exit 0; fi
if [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then
  printf 'MCP commands\nadd Add\nremove Remove\nlist List\nget Get\n'
  exit 0
fi
exit 2
`)
	writeProbeExecutable(t, dir, "fake-mcp-mention", `
if [ "$1" = "--version" ]; then echo "fake agent 1.0"; exit 0; fi
if [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then echo "MCP is mentioned here"; exit 0; fi
exit 2
`)
	writeProbeExecutable(t, dir, "fake-mcp-failing", `
if [ "$1" = "--version" ]; then echo "fake agent 1.0"; exit 0; fi
if [ "$1" = "mcp" ] && [ "$2" = "--help" ]; then
  printf 'MCP commands\nadd remove list get\n'
  exit 7
fi
exit 2
`)

	positive := probeCapabilitySignals("fake-mcp-positive", "generic")
	if !positive.MCPCLI {
		t.Fatalf("positive management help was not detected: %+v", positive)
	}
	mention := probeCapabilitySignals("fake-mcp-mention", "generic")
	if mention.MCPCLI {
		t.Fatalf("bare MCP mention incorrectly detected as MCP CLI: %+v", mention)
	}
	failing := probeCapabilitySignals("fake-mcp-failing", "generic")
	if failing.MCPCLI {
		t.Fatalf("nonzero MCP help incorrectly detected as MCP CLI: %+v", failing)
	}
	if failing.ProbeCommandErr == "" {
		t.Fatal("nonzero MCP probe did not retain an error")
	}
}

func TestProbeCommandTimeoutIsConfigurable(t *testing.T) {
	original := commandProbeTimeout
	commandProbeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { commandProbeTimeout = original })

	dir := t.TempDir()
	path := writeProbeExecutable(t, dir, "slow-probe", "sleep 1\n")
	_, err := probeCommand(path)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("probeCommand timeout error = %v, want timed out", err)
	}
}
