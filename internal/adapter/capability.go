package adapter

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type Level string

const (
	LevelA Level = "A"
	LevelB Level = "B"
	LevelC Level = "C"
)

// Evidence is one verifiable signal used to choose an attachment level. A
// product name alone is never evidence of a lifecycle integration.
type Evidence struct {
	Capability string `json:"capability"`
	Available  bool   `json:"available"`
	Source     string `json:"source"`
	Detail     string `json:"detail,omitempty"`
}

// Detection is the capability report produced by `shendu attach --auto`.
// The user never selects a level manually.
type Detection struct {
	AgentName         string     `json:"agent_name"`
	Kind              string     `json:"kind"`
	AgentVersion      string     `json:"agent_version,omitempty"`
	Level             Level      `json:"level"`
	Adapter           string     `json:"adapter"`
	AutoInstall       bool       `json:"auto_install"`
	Evidence          []Evidence `json:"evidence"`
	Capabilities      []string   `json:"capabilities"`
	AutoCoveredEvents []string   `json:"auto_covered_events"`
	UnsupportedParts  []string   `json:"unsupported_parts"`
	ConfigPaths       []string   `json:"config_paths,omitempty"`
	Warnings          []string   `json:"warnings,omitempty"`
	Instructions      []string   `json:"instructions,omitempty"`
}

var commandProbeTimeout = 2 * time.Second

type capabilitySignals struct {
	BinaryPath           string
	BinarySource         string
	Version              string
	VersionError         string
	MCPCLI               bool
	MCPCLIDetail         string
	CodexHooks           bool
	CodexHooksDetail     string
	CodexHookTrust       bool
	CodexHookTrustDetail string
	HermesRuntime        bool
	CodexRuntime         bool
	GenericRuntime       bool
	ProbeCommandErr      string
}

func Detect(agentName, kind string) Detection {
	agentName = firstNonEmpty(agentName, "generic")
	kind = NormalizeKind(kind, agentName)
	return detectWithSignals(agentName, kind, probeCapabilitySignals(agentName, kind))
}

func detectWithSignals(agentName, kind string, signals capabilitySignals) Detection {
	detection := Detection{
		AgentName:         agentName,
		Kind:              kind,
		AgentVersion:      firstOutputLine(signals.Version),
		Evidence:          []Evidence{},
		Capabilities:      []string{},
		AutoCoveredEvents: []string{},
		UnsupportedParts:  []string{},
	}

	detection.Evidence = append(detection.Evidence, Evidence{
		Capability: "shell",
		Available:  true,
		Source:     "current_process",
		Detail:     "shendu attach 由当前 Agent 的可执行环境启动，因此具备 CLI/Shell 接入路径",
	})
	if strings.TrimSpace(signals.BinaryPath) != "" {
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability: "executable",
			Available:  true,
			Source:     firstNonEmpty(signals.BinarySource, "path"),
			Detail:     signals.BinaryPath,
		})
	} else {
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability: "executable",
			Available:  false,
			Source:     "path",
			Detail:     "未在 PATH 中找到当前 Agent 的可执行文件",
		})
	}

	switch kind {
	case "hermes":
		configPath := HermesConfigPath()
		detection.ConfigPaths = []string{configPath}
		hooksVerified := strings.TrimSpace(signals.BinaryPath) != "" || signals.HermesRuntime
		detection.Evidence = append(detection.Evidence,
			Evidence{
				Capability: "hooks",
				Available:  hooksVerified,
				Source:     hermesEvidenceSource(signals),
				Detail:     hermesEvidenceDetail(signals),
			},
			Evidence{
				Capability: "hermes_config",
				Available:  true,
				Source:     "filesystem",
				Detail:     configPath,
			},
		)
		if hooksVerified {
			detection.Level = LevelA
			detection.Adapter = "hermes-hooks"
			detection.AutoInstall = true
			detection.Capabilities = []string{"hooks", "shell"}
			detection.AutoCoveredEvents = []string{
				"session.started",
				"turn.started",
				"turn.completed",
			}
			detection.UnsupportedParts = []string{
				"session.ended：Hermes 当前版本的结束 hook 时机不可靠，神都不会安装该 hook",
				"完整会话正文：只记录结构化任务摘要，完整转录仍需显式导入",
			}
			if signals.BinaryPath == "" {
				detection.Warnings = append(detection.Warnings, "未在 PATH 中找到 hermes 命令；检测到 Hermes 运行环境，将安装 hooks，但请确认实际使用的 Hermes 版本支持这些 hook 名称。")
			}
			detection.Instructions = []string{
				"首次使用 hooks 时需执行 `hermes --accept-hooks chat`，或设置 HERMES_ACCEPT_HOOKS=1。",
				"配置或更新 hooks 后，新建 Hermes 会话即可自动记录已验证的 session/turn 生命周期。",
			}
			return detection
		}

		detection.Level = LevelB
		detection.Adapter = "process-wrapper"
		detection.Capabilities = []string{"shell"}
		detection.AutoCoveredEvents = []string{
			"session.started",
			"turn.started",
			"turn.completed",
			"session.ended",
		}
		detection.UnsupportedParts = []string{
			"Hermes 原生 hooks 未通过可执行文件或运行环境证据验证，本轮不会写入 Hermes hooks",
			"内部每轮对话边界与完整会话正文",
		}
		detection.Warnings = []string{"只识别到 Hermes 名称，但没有足够的 hooks 证据；已降级为 B 级，不能声称会自动监听 Hermes 会话。"}
		detection.Instructions = []string{
			"安装或在 PATH 中暴露 hermes 后重新执行 `shendu attach --auto`，可重新探测 A 级 hooks。",
			"临时可使用 `shendu run --agent " + agentName + " --name \"显示名称\" -- <hermes-command>` 记录进程生命周期。",
		}
		return detection

	case "codex":
		detection.ConfigPaths = []string{CodexHooksPath()}
		detection.Evidence = append(detection.Evidence,
			Evidence{
				Capability: "codex_runtime",
				Available:  signals.CodexRuntime,
				Source:     "environment",
				Detail:     runtimeEvidenceDetail(signals.CodexRuntime, "CODEX_HOME/CODEX_SESSION_ID/CODEX_THREAD_ID"),
			},
			Evidence{
				Capability: "mcp_cli",
				Available:  signals.MCPCLI,
				Source:     "command_probe",
				Detail:     firstNonEmpty(signals.MCPCLIDetail, "codex mcp --help 未通过"),
			},
			Evidence{
				Capability: "hooks",
				Available:  signals.CodexHooks,
				Source:     "command_probe",
				Detail:     firstNonEmpty(signals.CodexHooksDetail, "codex features list 未确认 hooks stable=true"),
			},
			Evidence{
				Capability: "hooks_trust",
				Available:  signals.CodexHookTrust,
				Source:     "codex_app_server",
				Detail:     firstNonEmpty(signals.CodexHookTrustDetail, "未能读取 Codex hooks/list"),
			},
		)
		if signals.CodexHooks {
			detection.Level = LevelA
			detection.Adapter = "codex-hooks"
			detection.AutoInstall = true
			detection.Capabilities = []string{"hooks", "shell"}
			detection.AutoCoveredEvents = []string{
				"session.started",
				"turn.started",
				"turn.completed",
				"session.ended",
			}
			detection.UnsupportedParts = []string{
				"完整会话正文：只记录生命周期与结构化摘要，完整转录仍需显式导入",
				"当前已运行会话不会热加载新 hooks；初始化后必须新建 Codex 会话",
			}
			detection.Instructions = []string{
				"attach 会安全合并 `~/.codex/hooks.json`，只管理带 `--managed-by shendu` 的 handlers。",
				"安装后必须新建 Codex 会话，并在 Codex 中审查并批准神都 hooks。",
				"批准后，SessionStart 只建立会话；第一条用户消息才会创建或复用任务楼并创建执行房间。",
			}
			if !signals.CodexHookTrust {
				detection.Warnings = append(detection.Warnings, "神都 hooks 尚未全部通过 Codex 信任检查；配置存在不等于运行时会执行 hooks。")
			}
			return detection
		}

		detection.Level = LevelC
		detection.Adapter = "codex-mcp"
		detection.Capabilities = []string{"shell"}
		detection.AutoCoveredEvents = []string{}
		detection.UnsupportedParts = []string{
			"未通过 `codex features list` 确认 hooks stable=true，attach 不会修改 Codex hooks",
			"不会自动捕获 Codex 会话或对话轮次；必须由 Agent 主动调用 MCP/CLI/REST",
			"完整会话正文仍需显式导入",
		}
		detection.Warnings = []string{
			"当前 Codex hooks 能力未经证据确认，已安全降级为 C 级。",
			"C 级仅提供主动上报接口，不表示 Codex 已接入或会自动同步。",
		}
		detection.Instructions = []string{
			"升级 Codex 后重新运行 `shendu attach --auto --agent " + agentName + " --kind codex`。",
			"在 hooks 能力确认前，可手动使用神都 CLI/REST/MCP 主动记录任务状态。",
		}
		return detection

	default:
		detection.Adapter = "process-wrapper"
		detection.Level = LevelB
		detection.Capabilities = []string{"shell"}
		detection.AutoCoveredEvents = []string{
			"session.started",
			"turn.started",
			"turn.completed",
			"session.ended",
		}
		detection.UnsupportedParts = []string{
			"只能覆盖 shendu run 包装的进程开始和结束，不能自动拆分 Agent 内部每轮对话",
			"完整会话正文仍需显式导入",
		}
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability: "native_mcp",
			Available:  signals.MCPCLI,
			Source:     "command_probe",
			Detail:     firstNonEmpty(signals.MCPCLIDetail, "未探测到可执行的 `<agent> mcp --help`"),
		})
		if signals.MCPCLI {
			detection.Level = LevelC
			detection.Adapter = "agent-mcp-manual"
			detection.Capabilities = []string{"mcp", "shell"}
			detection.AutoCoveredEvents = []string{}
			detection.UnsupportedParts = []string{
				"已探测到 Agent 提供 MCP 命令，但未知宿主的配置格式，attach 不会冒险修改其配置",
				"MCP 工具存在不等于 Agent 会自动调用，也不等于已自动捕获会话",
				"完整会话正文仍需显式导入",
			}
			detection.Warnings = []string{"原生 MCP 仅证明工具接口存在；仍需在 Agent 中注册并实际调用 `shendu mcp`，神都才会收到事件。"}
			detection.Instructions = []string{
				"在该 Agent 的 MCP 配置中手动注册：`<绝对路径>/shendu mcp --agent " + agentName + "`。",
				"确认工具调用成功后，再使用 `shendu doctor --agent " + agentName + "` 检查服务、凭证和认证状态。",
			}
			return detection
		}

		if signals.GenericRuntime {
			detection.Evidence = append(detection.Evidence, Evidence{
				Capability: "agent_runtime",
				Available:  true,
				Source:     "environment",
				Detail:     "检测到当前 Agent 的运行环境变量，但没有据此推断 MCP 或 hooks 能力",
			})
		}
		detection.Warnings = []string{
			"未发现可安全安装的原生生命周期 hooks；attach 只能确认 Shell 能力并输出 B 级包装路径。",
			"Generic/DeepSeek/WorkBuddy 默认保持 B；只有真实可执行的 MCP 命令探测通过时才会升级为 C。",
		}
		detection.Instructions = []string{
			"使用 `shendu run --agent " + agentName + " --name \"显示名称\" -- <agent-command>` 启动 Agent，以记录进程生命周期。",
			"如果该 Agent 原生支持 MCP，可在其配置中手动注册 `shendu mcp --agent " + agentName + "`。",
		}
		return detection
	}
}

func probeCapabilitySignals(agentName, kind string) capabilitySignals {
	signals := capabilitySignals{
		HermesRuntime:  hasAnyEnv("HERMES_SESSION_ID", "HERMES_HOME", "HERMES_PROFILE"),
		CodexRuntime:   hasAnyEnv("CODEX_HOME", "CODEX_SESSION_ID", "CODEX_THREAD_ID"),
		GenericRuntime: hasAnyEnv("DEEPSEEK_HOME", "DEEPSEEK_SESSION_ID", "WORKBUDDY_HOME", "WORKBUDDY_SESSION_ID"),
	}

	binaryNames := []string{}
	switch kind {
	case "hermes":
		binaryNames = []string{"hermes"}
	case "codex":
		binaryNames = []string{"codex"}
	case "deepseek":
		binaryNames = []string{"deepseek", agentName}
	case "workbuddy":
		binaryNames = []string{"workbuddy", agentName}
	default:
		binaryNames = []string{agentName}
	}
	path, source := findExecutable(binaryNames...)
	signals.BinaryPath = path
	signals.BinarySource = source
	if path == "" {
		return signals
	}
	if version, err := probeCommand(path, "--version"); err != nil {
		signals.VersionError = err.Error()
	} else {
		signals.Version = version
	}

	if kind == "codex" && !codexHookRuntimeVerified(signals.Version) {
		if fallbackPath, fallbackSource := findKnownCodexRuntime(); fallbackPath != "" && fallbackPath != path {
			if fallbackVersion, err := probeCommand(fallbackPath, "--version"); err == nil && codexHookRuntimeVerified(fallbackVersion) {
				path = fallbackPath
				source = fallbackSource
				signals.BinaryPath = path
				signals.BinarySource = source
				signals.Version = fallbackVersion
				signals.VersionError = ""
			}
		}
	}

	switch kind {
	case "codex", "deepseek", "workbuddy", "generic":
		output, err := probeCommand(path, "mcp", "--help")
		looksLikeMCP := isMCPManagementHelp(output)
		if err == nil && looksLikeMCP {
			signals.MCPCLI = true
			signals.MCPCLIDetail = fmt.Sprintf("%s mcp --help 可执行: %s", path, firstOutputLine(output))
		} else if err != nil {
			signals.ProbeCommandErr = err.Error()
			if looksLikeMCP {
				signals.MCPCLIDetail = fmt.Sprintf("%s mcp --help 返回非零退出码，但有 MCP 帮助输出: %s", path, firstOutputLine(output))
			}
		} else {
			signals.MCPCLIDetail = fmt.Sprintf("%s mcp --help 未返回 MCP 能力信息", path)
		}
	}
	if kind == "codex" {
		output, err := probeCommand(path, "features", "list")
		if err == nil && codexHooksStable(output) && codexHookRuntimeVerified(signals.Version) {
			signals.CodexHooks = true
			signals.CodexHooksDetail = fmt.Sprintf("%s features list 可执行: hooks stable=true", path)
			cwd, _ := os.Getwd()
			signals.CodexHookTrust, signals.CodexHookTrustDetail = InspectCodexHookTrust(path, cwd)
		} else if err != nil {
			signals.CodexHooksDetail = fmt.Sprintf("%s features list 失败: %v", path, err)
		} else if codexHooksStable(output) {
			signals.CodexHooksDetail = fmt.Sprintf("%s 声明 hooks stable=true，但版本 %s 低于已实测支持自动执行生命周期 hooks 的最低版本 0.171.0-alpha.13", path, firstOutputLine(signals.Version))
		} else {
			signals.CodexHooksDetail = fmt.Sprintf("%s features list 未报告 hooks stable=true", path)
		}
	}
	return signals
}

func codexHooksStable(output string) bool {
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 3 && fields[0] == "hooks" && fields[1] == "stable" && fields[2] == "true" {
			return true
		}
	}
	return false
}

// codexHookRuntimeVerified is intentionally a minimum tested runtime gate,
// not merely a feature-flag declaration. Codex 0.139 reports hooks as stable
// but does not execute user lifecycle hooks in normal sessions.
func codexHookRuntimeVerified(version string) bool {
	version = strings.TrimSpace(version)
	start := strings.IndexAny(version, "0123456789")
	if start < 0 {
		return false
	}
	version = version[start:]
	end := 0
	for end < len(version) {
		r := version[end]
		if (r >= '0' && r <= '9') || r == '.' || r == '-' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			end++
			continue
		}
		break
	}
	version = strings.TrimSpace(version[:end])
	core, prerelease, _ := strings.Cut(version, "-")
	parts := strings.Split(core, ".")
	numbers := make([]int, 3)
	for i := 0; i < len(parts) && i < len(numbers); i++ {
		if _, err := fmt.Sscanf(parts[i], "%d", &numbers[i]); err != nil {
			return false
		}
	}
	minimum := []int{0, 171, 0}
	for i := range minimum {
		if numbers[i] > minimum[i] {
			return true
		}
		if numbers[i] < minimum[i] {
			return false
		}
	}
	// 0.171.0-alpha.13 was the first release verified end-to-end by Shendu.
	return strings.HasPrefix(strings.ToLower(prerelease), "alpha.13")
}

func findKnownCodexRuntime() (string, string) {
	if value := strings.TrimSpace(os.Getenv("SHENDU_CODEX_EXECUTABLE")); value != "" {
		if info, err := os.Stat(value); err == nil && !info.IsDir() {
			return value, "SHENDU_CODEX_EXECUTABLE"
		}
	}
	if runtime.GOOS != "darwin" {
		return "", ""
	}
	for _, candidate := range []string{
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex",
		filepath.Join(os.Getenv("HOME"), "Applications", "ChatGPT.app", "Contents", "Resources", "codex-cli", "CodexCLI.app", "Contents", "MacOS", "codex"),
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate, "ChatGPT.app"
		}
	}
	return "", ""
}

func findExecutable(names ...string) (string, string) {
	seen := map[string]struct{}{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		if path, err := exec.LookPath(name); err == nil {
			return path, "PATH"
		}
	}
	return "", ""
}

func isMCPManagementHelp(output string) bool {
	words := map[string]bool{}
	for _, field := range strings.FieldsFunc(strings.ToLower(output), func(r rune) bool {
		return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_')
	}) {
		words[field] = true
	}
	hasMCP := words["mcp"] || (words["model"] && words["context"] && words["protocol"])
	return hasMCP && words["add"] && words["remove"] && words["list"] && words["get"]
}

func probeCommand(binary string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandProbeTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...) //nolint:gosec // binary is resolved from PATH and arguments are fixed probes.
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		return string(output), fmt.Errorf("command probe timed out: %s %s", binary, strings.Join(args, " "))
	}
	if err != nil {
		return string(output), fmt.Errorf("%s %s: %w", binary, strings.Join(args, " "), err)
	}
	return string(output), nil
}

func hasAnyEnv(keys ...string) bool {
	for _, key := range keys {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func firstOutputLine(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	line, _, _ := strings.Cut(value, "\n")
	return strings.TrimSpace(line)
}

func hermesEvidenceSource(signals capabilitySignals) string {
	if strings.TrimSpace(signals.BinaryPath) != "" {
		return "executable"
	}
	if signals.HermesRuntime {
		return "environment"
	}
	return "none"
}

func hermesEvidenceDetail(signals capabilitySignals) string {
	switch {
	case strings.TrimSpace(signals.BinaryPath) != "":
		detail := "已找到 Hermes 可执行文件，按已验证 hooks 契约判定 A 级"
		if signals.VersionError != "" {
			detail += "；版本探测失败: " + signals.VersionError
		}
		return detail
	case signals.HermesRuntime:
		return "检测到 Hermes 运行环境变量，按当前宿主上下文判定 A 级"
	default:
		return "没有 hermes 可执行文件或 Hermes 运行环境证据，不能假定 hooks 可用"
	}
}

func runtimeEvidenceDetail(available bool, keys string) string {
	if available {
		return "检测到运行环境信号: " + keys
	}
	return "未检测到运行环境信号: " + keys
}

func NormalizeKind(kind, agentName string) string {
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind != "" && kind != "generic" && kind != "shell" {
		return kind
	}
	name := strings.ToLower(agentName)
	switch {
	case strings.Contains(name, "hermes"):
		return "hermes"
	case strings.Contains(name, "codex"):
		return "codex"
	case strings.Contains(name, "deepseek"):
		return "deepseek"
	case strings.Contains(name, "workbuddy"):
		return "workbuddy"
	default:
		return "generic"
	}
}

func HermesConfigPath() string {
	if value := strings.TrimSpace(os.Getenv("HERMES_CONFIG")); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".hermes", "config.yaml")
}

func HostID() string {
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		return runtime.GOOS + "-unknown-host"
	}
	return strings.TrimSpace(host)
}

// ValidateAgentName keeps agent names safe for credential filenames and for
// command arguments written into third-party configuration files.
func ValidateAgentName(name string) error {
	if name == "" {
		return fmt.Errorf("agent name is required")
	}
	if len(name) > 64 {
		return fmt.Errorf("agent name is too long (maximum 64 characters)")
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return fmt.Errorf("agent name %q contains unsupported character %q", name, r)
	}
	return nil
}

// ShellQuote quotes one command argument for the command-line format consumed
// by the target Agent. Hermes on Windows uses shlex.split(posix=False), so a
// Windows value containing an ASCII double quote cannot be represented
// reliably and is rejected rather than silently mangled.
func ShellQuote(value string) (string, error) {
	return shellQuoteForOS(value, runtime.GOOS)
}

func shellQuoteForOS(value, goos string) (string, error) {
	if strings.ContainsRune(value, '\x00') {
		return "", fmt.Errorf("command argument contains NUL")
	}
	if strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("command argument contains a newline")
	}
	if goos == "windows" {
		if strings.ContainsRune(value, '"') {
			return "", fmt.Errorf("command argument contains an ASCII double quote, which Hermes cannot represent safely on Windows")
		}
		if value == "" || strings.ContainsAny(value, " \t'") {
			return `"` + value + `"`, nil
		}
		return value, nil
	}
	return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'", nil
}
