package adapter

import (
	"bytes"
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
	Capability      string `json:"capability"`
	Available       bool   `json:"available"`
	Source          string `json:"source"`
	Detail          string `json:"detail,omitempty"`
	Attempted       bool   `json:"attempted"`
	Stage           string `json:"stage,omitempty"`
	Reason          string `json:"reason,omitempty"`
	CandidateSource string `json:"candidate_source,omitempty"`
}

// Detection is the capability report produced by `shendu attach --auto`.
// The user never selects a level manually.
type Detection struct {
	AgentName         string     `json:"agent_name"`
	Kind              string     `json:"kind"`
	IdentityStatus    string     `json:"identity_status,omitempty"`
	AgentVersion      string     `json:"agent_version,omitempty"`
	RuntimeExecutable string     `json:"runtime_executable,omitempty"`
	RuntimeSource     string     `json:"runtime_source,omitempty"`
	Level             Level      `json:"level"`
	Adapter           string     `json:"adapter"`
	AutoInstall       bool       `json:"auto_install"`
	TransportModes    []string   `json:"transport_modes,omitempty"`
	Evidence          []Evidence `json:"evidence"`
	Capabilities      []string   `json:"capabilities"`
	AutoCoveredEvents []string   `json:"auto_covered_events"`
	UnsupportedParts  []string   `json:"unsupported_parts"`
	ConfigPaths       []string   `json:"config_paths,omitempty"`
	Warnings          []string   `json:"warnings,omitempty"`
	Ambiguities       []string   `json:"ambiguities,omitempty"`
	Instructions      []string   `json:"instructions,omitempty"`
	// NextSteps is the host-specific runbook: what must happen after init, in
	// order, which steps only the user can perform, and how to verify each.
	NextSteps []NextStep `json:"next_steps,omitempty"`
	// InstructionTarget names where the host keeps standing instructions, so
	// agents keep calling the task tools in later sessions.
	InstructionTarget string `json:"instruction_target,omitempty"`
}

// NextStep is one action between "installed" and "verified".
type NextStep struct {
	Action     string `json:"action"`
	UserAction bool   `json:"user_action"`
	Verify     string `json:"verify"`
}

// Cold starts on Windows are slow: hermes --version takes ~7s cold and
// hermes hooks --help ~2.5s warm, so a 2s budget made A-level detection
// depend on whether the interpreter cache happened to be warm.
var commandProbeTimeout = 10 * time.Second
var capabilityProbeTimeout = 30 * time.Second

// DetectionOptions carries explicit user intent. Explicit values select what to
// inspect, but never become capability evidence until the corresponding probe
// succeeds.
type DetectionOptions struct {
	ExplicitExecutable string
	IdentityStatus     string
	Ambiguities        []string
	DryRun             bool
}

type capabilitySignals struct {
	BinaryPath            string
	BinarySource          string
	CandidateSource       string
	ExecutableAttempted   bool
	ExecutableReason      string
	Version               string
	VersionError          string
	MCPCLI                bool
	MCPCLIAttempted       bool
	MCPCLIReason          string
	MCPCLIStage           string
	MCPCLIDetail          string
	CodexHooks            bool
	CodexHooksAttempted   bool
	CodexHooksReason      string
	CodexHooksDetail      string
	CodexHookTrust        bool
	CodexHookTrustAttempt bool
	CodexHookTrustDetail  string
	HermesHooksContract   bool
	HermesHooksAttempted  bool
	HermesHooksReason     string
	HermesRuntime         bool
	CodexRuntime          bool
	GenericRuntime        bool
	DSHRuntime            bool
	DSHHooksBridge        bool
	ClaudeHooks           bool
	PiRuntime             bool
	DSHHooksBridgePath    string
	RuntimeConfirmed      bool
	Ambiguities           []string
	ProbeCommandErr       string
	DryRun                bool
}

func Detect(agentName, kind string) Detection {
	return DetectWithOptions(agentName, kind, DetectionOptions{})
}

func DetectWithOptions(agentName, kind string, options DetectionOptions) Detection {
	agentName = firstNonEmpty(agentName, "generic")
	kind = NormalizeKind(kind, agentName)
	detection := detectWithSignals(agentName, kind, probeCapabilitySignalsWithOptions(agentName, kind, options))
	detection.IdentityStatus = firstNonEmpty(options.IdentityStatus, detection.IdentityStatus)
	for _, ambiguity := range options.Ambiguities {
		detection.Ambiguities = appendUniqueString(detection.Ambiguities, ambiguity)
	}
	return detection
}

func detectWithSignals(agentName, kind string, signals capabilitySignals) Detection {
	detection := detectWithSignalsRaw(agentName, kind, signals)
	attachNextSteps(&detection, agentName)
	return detection
}

// attachNextSteps derives the host runbook from the chosen adapter. Keeping it
// in one place is what lets the skill stay host-agnostic: it only follows
// the steps init returns.
func attachNextSteps(detection *Detection, agentName string) {
	doctor := "shendu doctor --agent " + agentName + " --json"
	observed := doctor + " 中 runtime_observed=true"
	handshake := doctor + " 中 mcp_initialized_at 非空"
	var steps []NextStep
	switch detection.Adapter {
	case "hermes-hooks":
		steps = []NextStep{
			{Action: "在真实终端运行一次 `hermes chat`：前台 CLI 会逐条询问是否允许神都的 3 条 hooks，回答 y 后退出；Desktop/gateway 自己永远不会提示", UserAction: true, Verify: "hermes hooks list 中 3 条 hooks 显示已 allowlisted；随后 " + observed},
			{Action: "新建 Hermes 会话并发送一条消息；MCP 工具已写入 config.yaml，会话启动后自动加载", UserAction: true, Verify: handshake},
		}
	case "codex-hooks":
		steps = []NextStep{
			{Action: "新建 Codex 会话（当前会话不会热加载 hooks）", UserAction: true, Verify: observed},
			{Action: "在 Codex 中审查并批准神都 hooks", UserAction: true, Verify: observed},
		}
	case "dsh-hooks":
		steps = []NextStep{
			{Action: "重启 DSH Desktop（patch 层只在进程启动时读取）", UserAction: true, Verify: observed},
			{Action: "在 DSH Desktop 的 MCP 设置中添加 server：命令为 shendu 可执行文件绝对路径，参数 mcp --agent " + agentName, UserAction: true, Verify: handshake},
			{Action: "确认 DSH 已启用 agent-instructions 插件（它读取 AGENTS.md）；若未启用，在 profile 的 patch 层启用后重启", UserAction: true, Verify: "在 DSH 新建会话，询问它是否读取了当前项目的 AGENTS.md"},
		}
	case "claude-hooks":
		steps = []NextStep{
			{Action: "新建 Claude Code 会话，并在它提示时审查神都 hooks 的变更", UserAction: true, Verify: observed},
		}
	case "pi-extension":
		steps = []NextStep{
			{Action: "重启 pi（扩展在会话启动时加载）", UserAction: true, Verify: observed},
			{Action: "在 pi 中运行一次任务，确认 shendu 工具可调用", UserAction: true, Verify: handshake},
		}
	case "codex-mcp", "agent-mcp-manual":
		steps = []NextStep{
			{Action: "在该 Agent 的 MCP 配置中注册 shendu mcp --agent " + agentName, UserAction: true, Verify: handshake},
		}
	case "process-wrapper":
		if detection.Kind == "deepseek" {
			steps = append(steps, NextStep{
				Action:     "安装 DSH hooks 桥接包 " + dshHooksBridgePlugin + " 到 profiles/node_modules，然后重新运行 init 升级为 A 级",
				UserAction: true,
				Verify:     "重新运行 init --auto --dry-run --json 应报告 level=A；随后 " + doctor,
			})
		}
		steps = append(steps, NextStep{
			Action:     "用 shendu run --agent " + agentName + " --name <显示名称> -- <agent-command> 重新启动 Agent 会话",
			UserAction: true,
			Verify:     observed,
		})
	}
	detection.InstructionTarget = "宿主的系统提示或记忆设置"
	if path := StandingInstructionsPath(detection.Kind); path != "" && detection.Level == LevelA {
		detection.InstructionTarget = path
	}
	switch detection.Kind {
	case "codex":
		if detection.InstructionTarget == "宿主的系统提示或记忆设置" {
			detection.InstructionTarget = "仓库 AGENTS.md 或 ~/.codex/AGENTS.md"
		}
	case "hermes":
		if detection.InstructionTarget == "宿主的系统提示或记忆设置" {
			detection.InstructionTarget = "Hermes 的 SOUL.md"
		}
	case "deepseek":
		// DSH's agent-instructions plugin loads the same AGENTS.md chain as
		// Codex: global ~/.dsh/AGENTS.md plus every project directory from
		// the .git root down to the working directory.
		detection.InstructionTarget = "项目根目录的 AGENTS.md（与 Codex 共用）或 ~/.dsh/AGENTS.md"
	}
	action := "把常驻指令片段加入 " + detection.InstructionTarget + "，让后续会话持续调用任务工具"
	if detection.Level == LevelA {
		action = "init 已把常驻指令受管块写入 " + detection.InstructionTarget + "（--dry-run 仅预览）；确认宿主会读取该文件"
	}
	steps = append(steps, NextStep{
		Action:     action,
		UserAction: detection.Level != LevelA,
		Verify:     "新会话中 Agent 在任务开始时调用 task_context、结束前调用 task_handoff",
	})
	if detection.IdentityStatus == "unknown" || detection.IdentityStatus == "ambiguous" {
		steps = append([]NextStep{{
			Action:     "显式提供 --agent NAME --kind KIND，或清理冲突的品牌环境变量",
			UserAction: true,
			Verify:     "init --auto --dry-run --json 报告 identity_status=confirmed",
		}}, steps...)
	}
	detection.NextSteps = steps
}

func detectWithSignalsRaw(agentName, kind string, signals capabilitySignals) Detection {
	detection := Detection{
		AgentName:         agentName,
		Kind:              kind,
		IdentityStatus:    "inferred",
		AgentVersion:      firstOutputLine(signals.Version),
		RuntimeExecutable: signals.BinaryPath,
		RuntimeSource:     signals.BinarySource,
		Evidence:          []Evidence{},
		Capabilities:      []string{},
		TransportModes:    []string{},
		AutoCoveredEvents: []string{},
		UnsupportedParts:  []string{},
		Ambiguities:       append([]string(nil), signals.Ambiguities...),
	}

	detection.Evidence = append(detection.Evidence, Evidence{
		Capability: "shell",
		Available:  true,
		Source:     "current_process",
		Detail:     "shendu init 由当前 Agent 的 Shell 环境启动，因此具备 CLI/Shell 接入路径",
		Attempted:  true,
		Stage:      "process_probe",
		Reason:     "shell_observed",
	})
	if strings.TrimSpace(signals.BinaryPath) != "" {
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability:      "executable",
			Available:       true,
			Source:          firstNonEmpty(signals.BinarySource, "path"),
			Detail:          signals.BinaryPath,
			Attempted:       true,
			Stage:           "candidate_discovery",
			Reason:          "executable_candidate_found",
			CandidateSource: firstNonEmpty(signals.CandidateSource, signals.BinarySource),
		})
	} else {
		reason := firstNonEmpty(signals.ExecutableReason, "no_executable_candidate")
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability:      "executable",
			Available:       false,
			Source:          firstNonEmpty(signals.CandidateSource, "candidate_discovery"),
			Detail:          "未找到可执行的当前 Agent 候选；这表示候选不存在，不表示宿主不支持 MCP/hooks。",
			Attempted:       signals.ExecutableAttempted,
			Stage:           "candidate_absent",
			Reason:          reason,
			CandidateSource: signals.CandidateSource,
		})
	}

	switch kind {
	case "hermes":
		configPath := HermesConfigPath()
		detection.ConfigPaths = []string{configPath}
		hooksVerified := strings.TrimSpace(signals.BinaryPath) != "" && strings.TrimSpace(signals.Version) != "" && signals.HermesHooksContract
		hooksReason := signals.HermesHooksReason
		if hooksReason == "" {
			if hooksVerified {
				hooksReason = "hooks_contract_observed"
			} else {
				hooksReason = "hooks_contract_unverified"
			}
		}
		detection.Evidence = append(detection.Evidence,
			Evidence{
				Capability:      "hooks",
				Available:       hooksVerified,
				Source:          "command_probe",
				Detail:          hermesEvidenceDetail(signals),
				Attempted:       signals.HermesHooksAttempted || strings.TrimSpace(signals.BinaryPath) != "",
				Stage:           "hooks_contract",
				Reason:          hooksReason,
				CandidateSource: firstNonEmpty(signals.CandidateSource, signals.BinarySource),
			},
			Evidence{
				Capability: "hermes_config",
				Available:  true,
				Source:     "filesystem",
				Detail:     configPath,
				Attempted:  true,
				Stage:      "config_path_resolution",
				Reason:     "config_path_resolved",
			},
		)
		if hooksVerified {
			detection.Level = LevelA
			detection.Adapter = "hermes-hooks"
			detection.AutoInstall = true
			detection.Capabilities = []string{"hooks", "mcp", "shell"}
			detection.TransportModes = []string{"hooks", "mcp", "manual"}
			detection.AutoCoveredEvents = []string{
				"session.started",
				"turn.started",
				"turn.completed",
			}
			detection.UnsupportedParts = []string{
				"session.ended：Hermes 当前版本的结束 hook 时机不可靠，神都不会安装该 hook",
				"完整会话正文：只记录结构化任务摘要，完整转录仍需显式导入",
			}
			detection.Evidence = append(detection.Evidence, Evidence{Capability: "mcp_config", Available: true, Source: "filesystem", Detail: configPath + " mcp_servers.shendu", Attempted: true, Stage: "config_path_resolution", Reason: "mcp_config_resolved"})
			detection.Instructions = []string{
				"Hermes 只在前台 CLI（真实终端里的 `hermes chat`）首次使用时询问是否允许 hooks；Desktop/gateway 不会提示，只会跳过未允许的 hooks。",
				"配置或更新 hooks 后，新建 Hermes 会话即可自动记录已验证的 session/turn 生命周期。",
				"神都 MCP 工具已注册到 config.yaml 的 mcp_servers.shendu，Hermes 重启后可直接调用。",
			}
			return detection
		}

		detection.Level = LevelB
		detection.Adapter = "process-wrapper"
		detection.Capabilities = []string{"shell"}
		detection.TransportModes = []string{"wrapper", "manual"}
		detection.AutoCoveredEvents = []string{
			"session.started",
			"turn.started",
			"turn.completed",
			"session.ended",
		}
		detection.UnsupportedParts = []string{
			"Hermes 原生 hooks 未通过版本与 hooks 管理命令契约验证，本轮不会写入 Hermes hooks",
			"内部每轮对话边界与完整会话正文",
		}
		detection.Warnings = []string{"只识别到 Hermes 名称或环境，但没有通过 `hermes --version` 与 `hermes hooks --help` 契约；已安全降级为 B 级。"}
		detection.Instructions = []string{
			"修复或安装可执行的 Hermes CLI 后重新执行 `shendu init --auto --agent hermes --kind hermes`。",
			"临时可使用 `shendu run --agent " + agentName + " --name \"显示名称\" -- <hermes-command>` 记录进程生命周期。",
		}
		return detection

	case "codex":
		detection.ConfigPaths = []string{CodexHooksPath()}
		mcpReason := firstNonEmpty(signals.MCPCLIReason, "not_attempted")
		if signals.MCPCLI && signals.MCPCLIReason == "" {
			mcpReason = "mcp_cli_observed"
		}
		detection.Evidence = append(detection.Evidence,
			Evidence{
				Capability: "codex_runtime",
				Available:  signals.CodexRuntime,
				Source:     "environment",
				Detail:     runtimeEvidenceDetail(signals.CodexRuntime, "CODEX_HOME/CODEX_SESSION_ID/CODEX_THREAD_ID"),
				Attempted:  true,
				Stage:      "environment_probe",
				Reason:     boolReason(signals.CodexRuntime, "runtime_signal_observed", "runtime_signal_absent"),
			},
			Evidence{
				Capability:      "mcp_cli",
				Available:       signals.MCPCLI,
				Source:          "command_probe",
				Detail:          firstNonEmpty(signals.MCPCLIDetail, "codex mcp --help 未通过"),
				Attempted:       signals.MCPCLIAttempted,
				Stage:           firstNonEmpty(signals.MCPCLIStage, "mcp_help"),
				Reason:          mcpReason,
				CandidateSource: firstNonEmpty(signals.CandidateSource, signals.BinarySource),
			},
			Evidence{
				Capability:      "hooks",
				Available:       signals.CodexHooks,
				Source:          "command_probe",
				Detail:          firstNonEmpty(signals.CodexHooksDetail, "codex features list 未确认 hooks stable=true"),
				Attempted:       signals.CodexHooksAttempted,
				Stage:           "feature_probe",
				Reason:          firstNonEmpty(signals.CodexHooksReason, boolReason(signals.CodexHooks, "hooks_capability_observed", "hooks_capability_unverified")),
				CandidateSource: firstNonEmpty(signals.CandidateSource, signals.BinarySource),
			},
			Evidence{
				Capability: "hooks_trust",
				Available:  signals.CodexHookTrust,
				Source:     "codex_app_server",
				Detail:     firstNonEmpty(signals.CodexHookTrustDetail, "未能读取 Codex hooks/list"),
				Attempted:  signals.CodexHookTrustAttempt,
				Stage:      "hooks_trust_probe",
				Reason:     firstNonEmpty(boolReason(signals.CodexHookTrustAttempt, "trust_probe_attempted", "deferred"), "deferred"),
			},
		)
		hooksInstallable := signals.CodexHooks && signals.RuntimeConfirmed
		if strings.TrimSpace(signals.BinaryPath) != "" {
			detection.RuntimeExecutable = signals.BinaryPath
			detection.RuntimeSource = signals.BinarySource
		}
		if hooksInstallable {
			detection.Level = LevelA
			detection.Adapter = "codex-hooks"
			detection.AutoInstall = true
			detection.Capabilities = []string{"hooks", "shell"}
			if signals.MCPCLI {
				detection.Capabilities = []string{"hooks", "mcp", "shell"}
			}
			detection.TransportModes = []string{"hooks", "manual"}
			if signals.MCPCLI {
				detection.TransportModes = append(detection.TransportModes, "mcp")
			}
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
				"init 会安全合并 `~/.codex/hooks.json`，只管理带 `--managed-by shendu` 的 handlers。",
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
		if signals.MCPCLI {
			detection.Capabilities = []string{"mcp", "shell"}
		}
		detection.TransportModes = []string{"manual"}
		if signals.MCPCLI {
			detection.TransportModes = append(detection.TransportModes, "mcp")
		}
		detection.AutoCoveredEvents = []string{}
		detection.UnsupportedParts = []string{
			"未同时确认当前 runtime 与 hooks stable 门槛，init 不会修改 Codex hooks",
			"不会自动捕获 Codex 会话或对话轮次；必须由 Agent 主动调用 MCP/CLI/REST",
			"完整会话正文仍需显式导入",
		}
		detection.Warnings = []string{
			"当前 Codex hooks 能力或当前运行时身份未经证据确认，已安全降级为 C 级。",
			"C 级仅提供主动上报接口，不表示 Codex 已接入或会自动同步。",
		}
		if len(signals.Ambiguities) > 0 {
			detection.Warnings = append(detection.Warnings, "检测到多个 Codex runtime 候选；没有静默用另一个 App bundle 冒充当前会话。")
		}
		detection.Instructions = []string{
			"如果已在 Codex 宿主中确认当前可执行文件，可重试 `shendu init --auto --agent codex --kind codex --executable /absolute/path/to/codex`。",
			"在 hooks 能力确认前，可注册并实际调用神都 MCP，或手动使用 CLI/REST 主动记录任务状态。",
		}
		return detection

	case "claude":
		if !signals.ClaudeHooks {
			detection = detectProcessWrapper(detection, agentName, signals)
			detection.Instructions = append([]string{"安装 Claude Code（存在 ~/.claude 或 CLAUDE_CONFIG_DIR）后重新运行 init，即可使用 hooks。"}, detection.Instructions...)
			return detection
		}
		detection.ConfigPaths = []string{ClaudeSettingsPath()}
		detection.Level = LevelA
		detection.Adapter = "claude-hooks"
		detection.AutoInstall = true
		detection.Capabilities = []string{"hooks", "shell"}
		detection.TransportModes = []string{"hooks", "manual"}
		if signals.MCPCLI {
			detection.Capabilities = []string{"hooks", "mcp", "shell"}
			detection.TransportModes = append(detection.TransportModes, "mcp")
		}
		detection.AutoCoveredEvents = []string{"session.started", "turn.started", "turn.completed"}
		detection.Evidence = append(detection.Evidence, Evidence{Capability: "hooks", Available: true, Source: "filesystem", Detail: ClaudeSettingsPath(), Attempted: true, Stage: "config_path_resolution", Reason: "hooks_config_resolved"})
		detection.Evidence = append(detection.Evidence, Evidence{Capability: "mcp_cli", Available: signals.MCPCLI, Source: "command_probe", Detail: firstNonEmpty(signals.MCPCLIDetail, "mcp --help 未通过"), Attempted: signals.MCPCLIAttempted, Stage: firstNonEmpty(signals.MCPCLIStage, "mcp_help"), Reason: firstNonEmpty(signals.MCPCLIReason, "not_attempted")})
		detection.UnsupportedParts = []string{"session.ended：Claude Code 的结束 hook 跨版本不稳定，神都不安装", "完整会话正文：只记录生命周期与结构化摘要"}
		detection.Instructions = []string{"init 会把神都 handlers 合并进 Claude Code 的 settings.json，只管理带 --managed-by shendu 的条目；首次会话 Claude Code 会提示审查 hooks 变更。"}
		return detection

	case "pi":
		// pi exposes lifecycle only through a TypeScript extension that pi
		// auto-discovers; MCP is registered through `pi mcp add`.
		if strings.TrimSpace(signals.BinaryPath) == "" {
			detection = detectProcessWrapper(detection, agentName, signals)
			detection.Instructions = append([]string{"安装 pi（npm i -g @earendil-works/pi-coding-agent）后重新运行 init。"}, detection.Instructions...)
			return detection
		}
		detection.ConfigPaths = []string{PiExtensionDir()}
		detection.Level = LevelA
		detection.Adapter = "pi-extension"
		detection.AutoInstall = true
		detection.Capabilities = []string{"hooks", "shell"}
		detection.TransportModes = []string{"hooks", "manual"}
		if signals.MCPCLI {
			detection.Capabilities = []string{"hooks", "mcp", "shell"}
			detection.TransportModes = append(detection.TransportModes, "mcp")
		}
		detection.AutoCoveredEvents = []string{"session.started", "turn.started", "turn.completed", "session.ended"}
		detection.Evidence = append(detection.Evidence, Evidence{Capability: "hooks", Available: true, Source: "environment", Detail: "pi extension API: session_start/input/turn_end/session_shutdown", Attempted: true, Stage: "runtime_probe", Reason: "runtime_signal_observed"})
		detection.Evidence = append(detection.Evidence, Evidence{Capability: "mcp_cli", Available: signals.MCPCLI, Source: "command_probe", Detail: firstNonEmpty(signals.MCPCLIDetail, "mcp --help 未通过"), Attempted: signals.MCPCLIAttempted, Stage: firstNonEmpty(signals.MCPCLIStage, "mcp_help"), Reason: firstNonEmpty(signals.MCPCLIReason, "not_attempted")})
		detection.UnsupportedParts = []string{"完整会话正文：只记录生命周期与结构化摘要"}
		detection.Instructions = []string{"init 会写入 pi 扩展 " + PiExtensionDir() + "（pi 自动发现），并执行 pi mcp add 注册神都工具。"}
		return detection

	case "deepseek":
		// DSH exposes lifecycle hooks through a bridge that reads a
		// Codex-dialect hooks file; without the bridge package installed it
		// falls through to the plain process wrapper.
		if !signals.DSHHooksBridge {
			detection = detectProcessWrapper(detection, agentName, signals)
			detection.Warnings = append(detection.Warnings,
				"未找到 DSH hooks 桥接包 "+dshHooksBridgePlugin+"（查找 "+filepath.Join(DSHHome(), "profiles", "node_modules")+"）；当前只能 B 级。")
			detection.Instructions = append([]string{
				"安装 " + dshHooksBridgePlugin + " 到 DSH 的 profiles/node_modules 后重新运行 `shendu init --auto --agent " + agentName + " --kind deepseek`，即可升级为 A 级 hooks。",
			}, detection.Instructions...)
			return detection
		}
		detection.ConfigPaths = []string{DSHPatchPath()}
		detection.Level = LevelA
		detection.Adapter = "dsh-hooks"
		detection.AutoInstall = true
		detection.Capabilities = []string{"hooks", "shell"}
		detection.TransportModes = []string{"hooks", "manual"}
		detection.AutoCoveredEvents = []string{"session.started", "turn.started", "turn.completed"}
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability: "hooks",
			Available:  true,
			Source:     "filesystem",
			Detail:     dshHooksBridgePlugin + " is installed; DSH reads it from the profile patch layer",
			Attempted:  true,
			Stage:      "bridge_probe",
			Reason:     "hooks_bridge_observed",
		})
		detection.UnsupportedParts = []string{
			"session.ended：DSH 桥接没有该事件，神都不会安装",
			"完整会话正文：只记录生命周期与结构化摘要，完整转录仍需显式导入",
			"DSH 只在进程启动时读取 patch 层；安装后必须重启 DSH",
		}
		detection.Instructions = []string{
			"init 会写入 DSH 专用 hooks 文件，并在 " + DSHPatchPath() + " 中挂载 " + dshHooksBridgePlugin + "；只管理 id 为 " + dshManagedPatchID + " 的条目。",
			"安装后必须重启 DSH Desktop；重启后第一次会话会自动建立会话，第一条消息创建或复用任务楼。",
		}
		return detection

	default:
		return detectProcessWrapper(detection, agentName, signals)
	}
}

// detectProcessWrapper is the B-level path shared by unknown hosts and DSH
// installs that lack the hooks bridge package.
func detectProcessWrapper(detection Detection, agentName string, signals capabilitySignals) Detection {
	detection.Adapter = "process-wrapper"
	detection.Level = LevelB
	detection.Capabilities = []string{"shell"}
	detection.TransportModes = []string{"wrapper", "manual"}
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
	nativeMCPReason := firstNonEmpty(signals.MCPCLIReason, "not_attempted")
	if strings.TrimSpace(signals.BinaryPath) == "" && !signals.MCPCLIAttempted {
		nativeMCPReason = "no_executable_candidate"
	}
	if signals.MCPCLI && signals.MCPCLIReason == "" {
		nativeMCPReason = "mcp_cli_observed"
	}
	detection.Evidence = append(detection.Evidence, Evidence{
		Capability:      "native_mcp",
		Available:       signals.MCPCLI,
		Source:          "command_probe",
		Detail:          firstNonEmpty(signals.MCPCLIDetail, "未找到可执行候选，因此未尝试 MCP help"),
		Attempted:       signals.MCPCLIAttempted,
		Stage:           firstNonEmpty(signals.MCPCLIStage, "candidate_absent"),
		Reason:          nativeMCPReason,
		CandidateSource: firstNonEmpty(signals.CandidateSource, signals.BinarySource),
	})
	if signals.MCPCLI {
		detection.Level = LevelC
		detection.Adapter = "agent-mcp-manual"
		detection.Capabilities = []string{"mcp", "shell"}
		detection.TransportModes = []string{"mcp", "manual"}
		detection.AutoCoveredEvents = []string{}
		detection.UnsupportedParts = []string{
			"已探测到 Agent 提供 MCP 命令，但未知宿主的配置格式，init 不会冒险修改其配置",
			"MCP 工具存在不等于 Agent 会自动调用，也不等于已自动捕获会话",
			"完整会话正文仍需显式导入",
		}
		detection.Warnings = []string{"原生 MCP 仅证明工具接口存在；仍需在 Agent 中注册并实际调用 `shendu mcp`，神都才会收到事件。"}
		detection.Instructions = []string{
			"在该 Agent 的 MCP 配置中手动注册：`<绝对路径>/shendu mcp --agent " + agentName + "`。",
			"确认 MCP initialize、tools/list 和一次 tools/call 成功后，再使用 `shendu doctor --agent " + agentName + "` 检查服务、凭证和认证状态。",
		}
		return detection
	}

	if signals.GenericRuntime || signals.DSHRuntime {
		detail := "检测到当前 Agent 的运行环境线索，但没有据此推断 MCP 或 hooks 能力"
		if signals.DSHRuntime {
			detail = "检测到 DSH_* 运行线索；DSH_NODE_EXECUTABLE 只作 runtime 线索，不能证明 harness CLI 或 MCP"
		}
		detection.Evidence = append(detection.Evidence, Evidence{
			Capability: "agent_runtime",
			Available:  true,
			Source:     "environment",
			Detail:     detail,
			Attempted:  true,
			Stage:      "environment_probe",
			Reason:     "runtime_signal_observed",
		})
	}
	detection.Warnings = []string{
		"未发现可安全安装的原生生命周期 hooks；init 只能确认 Shell 能力并输出 B 级包装路径。",
		"Generic/DeepSeek/WorkBuddy 默认保持 B；只有真实可执行的 MCP 命令探测通过时才会升级为 C。",
	}
	if signals.DSHRuntime {
		detection.Warnings = append(detection.Warnings, "DSH 的空缺是“MCP 契约尚未证实”，不是“DSH 不支持 MCP”；当前只提供合法 B/CLI/REST 路径。")
	}
	detection.Instructions = []string{
		"使用 `shendu run --agent " + agentName + " --name \"显示名称\" -- <agent-command>` 启动 Agent，以记录进程生命周期。",
		"如果该 Agent 原生支持 MCP，可在其配置中手动注册 `shendu mcp --agent " + agentName + "`，并分别验证 initialize、tools/list、tools/call。",
	}
	return detection
}

func probeCapabilitySignals(agentName, kind string) capabilitySignals {
	return probeCapabilitySignalsWithOptions(agentName, kind, DetectionOptions{})
}

func probeCapabilitySignalsWithOptions(agentName, kind string, options DetectionOptions) capabilitySignals {
	signals := capabilitySignals{
		HermesRuntime:  hasAnyEnv("HERMES_SESSION_ID", "HERMES_HOME", "HERMES_PROFILE"),
		CodexRuntime:   hasAnyEnv("CODEX_HOME", "CODEX_SESSION_ID", "CODEX_THREAD_ID"),
		GenericRuntime: hasAnyEnv("DEEPSEEK_HOME", "DEEPSEEK_SESSION_ID", "WORKBUDDY_HOME", "WORKBUDDY_SESSION_ID"),
		DSHRuntime:     hasAnyEnv("DSH_INSTALL_DIR", "DSH_NODE_EXECUTABLE", "DSH_HOME", "DSH_PROFILE"),
		DryRun:         options.DryRun,
	}
	if kind == "deepseek" || isDSHIdentity(agentName) {
		signals.DSHHooksBridge = DSHHooksBridgeInstalled()
	}
	if kind == "claude" {
		signals.ClaudeHooks = claudeHooksAvailable()
	}

	candidates, executableAmbiguity := capabilityExecutableCandidates(agentName, kind, options.ExplicitExecutable)
	signals.Ambiguities = append(signals.Ambiguities, executableAmbiguity...)
	if len(candidates) == 0 {
		if len(executableAmbiguity) > 0 {
			signals.CandidateSource = "explicit"
			signals.ExecutableAttempted = true
			signals.ExecutableReason = "explicit_executable_not_found"
			signals.MCPCLIStage = "candidate_invalid"
			signals.MCPCLIReason = "not_attempted_invalid_executable"
			signals.CodexHooksReason = "not_attempted_invalid_executable"
			return signals
		}
		signals.CandidateSource = candidateSourceHint(agentName, kind)
		signals.ExecutableAttempted = false
		signals.ExecutableReason = "no_executable_candidate"
		signals.MCPCLIStage = "candidate_absent"
		signals.MCPCLIReason = "not_attempted_no_candidate"
		signals.CodexHooksReason = "not_attempted_no_candidate"
		return signals
	}

	selected := candidates[0]
	signals.BinaryPath = selected.Path
	signals.BinarySource = selected.Source
	signals.CandidateSource = joinCandidateSources(candidates)
	signals.ExecutableAttempted = true
	signals.RuntimeConfirmed = runtimeCandidateConfirmed(kind, candidates, selected)

	ctx, cancel := context.WithTimeout(context.Background(), capabilityProbeTimeout)
	defer cancel()

	if version, err := probeCommandContext(ctx, selected.Path, "--version"); err != nil {
		signals.VersionError = err.Error()
	} else {
		signals.Version = strings.TrimSpace(version)
	}

	path := selected.Path
	switch kind {
	case "codex", "deepseek", "workbuddy", "generic", "pi", "claude":
		signals.MCPCLIAttempted = true
		signals.MCPCLIStage = "mcp_help"
		output, err := probeCommandContext(ctx, path, "mcp", "--help")
		looksLikeMCP := isMCPManagementHelp(output) || (kind == "pi" && piMCPManagementHelp(output))
		switch {
		case err == nil && looksLikeMCP:
			signals.MCPCLI = true
			signals.MCPCLIReason = "mcp_cli_observed"
			signals.MCPCLIDetail = fmt.Sprintf("%s mcp --help 可执行: %s", path, firstOutputLine(output))
		case err != nil:
			signals.MCPCLIReason = "execution_failed"
			signals.ProbeCommandErr = err.Error()
			detail := fmt.Sprintf("%s mcp --help 执行失败: %s", path, firstOutputLine(output))
			if strings.TrimSpace(output) == "" {
				detail = fmt.Sprintf("%s mcp --help 执行失败: %v", path, err)
			}
			signals.MCPCLIDetail = detail
		default:
			signals.MCPCLIReason = "unsupported_help"
			signals.MCPCLIDetail = fmt.Sprintf("%s mcp --help 成功但未返回 MCP 管理命令形状: %s", path, firstOutputLine(output))
		}
	}
	if kind == "codex" {
		signals.CodexHooksAttempted = true
		output, err := probeCommandContext(ctx, path, "features", "list")
		stable := err == nil && codexHooksStable(output)
		switch {
		case err != nil:
			signals.CodexHooksReason = "execution_failed"
			signals.CodexHooksDetail = fmt.Sprintf("%s features list 失败: %v", path, err)
		case stable && !codexHookRuntimeVerified(signals.Version):
			signals.CodexHooksReason = "version_unverified"
			signals.CodexHooksDetail = fmt.Sprintf("%s 声明 hooks stable=true，但版本 %s 低于已实测支持自动执行生命周期 hooks 的最低版本 0.171.0-alpha.13", path, firstOutputLine(signals.Version))
		case stable && !signals.RuntimeConfirmed:
			signals.CodexHooksReason = "runtime_ambiguous"
			signals.CodexHooksDetail = fmt.Sprintf("%s 声明 hooks stable=true，但当前会话 runtime 存在歧义，不能用该候选证明当前宿主能力", path)
		case stable:
			signals.CodexHooks = true
			signals.CodexHooksReason = "hooks_capability_observed"
			signals.CodexHooksDetail = fmt.Sprintf("%s features list 可执行: hooks stable=true", path)
		default:
			signals.CodexHooksReason = "hooks_capability_unverified"
			signals.CodexHooksDetail = fmt.Sprintf("%s features list 未报告 hooks stable=true", path)
		}
		if signals.CodexHooks {
			if options.DryRun {
				signals.CodexHookTrustAttempt = false
				signals.CodexHookTrustDetail = "dry-run 跳过 Codex app-server hooks trust 探测，避免宿主日志/state 副作用；信任状态延后验证"
			} else {
				cwd, _ := os.Getwd()
				signals.CodexHookTrustAttempt = true
				signals.CodexHookTrust, signals.CodexHookTrustDetail = InspectCodexHookTrust(path, cwd)
			}
		}
	}
	if kind == "hermes" {
		signals.HermesHooksAttempted = true
		if signals.VersionError != "" || strings.TrimSpace(signals.Version) == "" {
			signals.HermesHooksReason = "version_probe_failed"
		} else {
			output, err := probeCommandContext(ctx, path, "hooks", "--help")
			switch {
			case err != nil:
				signals.HermesHooksReason = "execution_failed"
			case hermesHooksManagementHelp(output):
				signals.HermesHooksContract = true
				signals.HermesHooksReason = "hooks_contract_observed"
			default:
				signals.HermesHooksReason = "unsupported_help"
			}
		}
	}
	return signals
}

type executableCandidate struct {
	Path   string
	Source string
}

var knownCodexRuntimeCandidateProvider = knownCodexRuntimeCandidates
var dshBundleLauncherProvider = dshBundleLaunchers

func capabilityExecutableCandidates(agentName, kind, explicit string) ([]executableCandidate, []string) {
	explicit = strings.TrimSpace(explicit)
	if explicit == "" && kind == "codex" {
		explicit = strings.TrimSpace(os.Getenv("SHENDU_CODEX_EXECUTABLE"))
	}
	if explicit != "" {
		if resolved, ok := resolveExecutableFile(explicit); ok {
			return []executableCandidate{{Path: resolved, Source: "explicit"}}, nil
		}
		return nil, []string{fmt.Sprintf("显式 executable 不存在或不可执行: %s", explicit)}
	}

	switch kind {
	case "codex":
		candidates := executableCandidatesFromNames("codex")
		candidates = append(candidates, knownCodexRuntimeCandidateProvider()...)
		candidates = uniqueCandidates(candidates)
		if len(candidates) > 1 {
			locations := make([]string, 0, len(candidates))
			for _, candidate := range candidates {
				locations = append(locations, candidate.Source+"="+candidate.Path)
			}
			return candidates, []string{"检测到多个 Codex runtime 候选，当前会话身份不确定: " + strings.Join(locations, "; ") + "；请用 --executable 明确选择当前宿主路径"}
		}
		return candidates, nil
	case "hermes":
		return executableCandidatesFromNames("hermes"), nil
	case "deepseek":
		return dshCandidatesWithAmbiguity(agentName)
	case "workbuddy":
		return executableCandidatesFromNames("workbuddy", agentName), nil
	default:
		if isDSHIdentity(agentName) || hasAnyEnv("DSH_INSTALL_DIR", "DSH_NODE_EXECUTABLE", "DSH_HOME", "DSH_PROFILE") {
			return dshCandidatesWithAmbiguity(agentName)
		}
		return executableCandidatesFromNames(agentName), nil
	}
}

func executableCandidatesFromNames(names ...string) []executableCandidate {
	path, source := findExecutable(names...)
	if path == "" {
		return nil
	}
	return []executableCandidate{{Path: path, Source: source}}
}

func knownCodexRuntimeCandidates() []executableCandidate {
	if runtime.GOOS != "darwin" {
		return nil
	}
	candidates := []executableCandidate{}
	for _, candidate := range []string{
		"/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex",
		filepath.Join(os.Getenv("HOME"), "Applications", "ChatGPT.app", "Contents", "Resources", "codex-cli", "CodexCLI.app", "Contents", "MacOS", "codex"),
	} {
		if executableFile(candidate) {
			candidates = append(candidates, executableCandidate{Path: candidate, Source: "ChatGPT.app"})
		}
	}
	return candidates
}

func dshCandidatesWithAmbiguity(agentName string) ([]executableCandidate, []string) {
	candidates := dshExecutableCandidates(agentName)
	if len(candidates) > 1 {
		locations := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			locations = append(locations, candidate.Source+"="+candidate.Path)
		}
		return candidates, []string{"检测到多个 DSH launcher 候选，当前 harness runtime 不确定: " + strings.Join(locations, "; ") + "；如需绑定当前宿主，请使用 --executable。"}
	}
	return candidates, nil
}

func dshExecutableCandidates(agentName string) []executableCandidate {
	candidates := executableCandidatesFromNames("dsh")
	installDir := strings.TrimSpace(os.Getenv("DSH_INSTALL_DIR"))
	if installDir != "" {
		if resolved, ok := resolveExecutableFile(installDir); ok {
			candidates = append([]executableCandidate{{Path: resolved, Source: "DSH_INSTALL_DIR"}}, candidates...)
		} else if info, err := os.Stat(installDir); err == nil && info.IsDir() {
			shapes := []string{
				filepath.Join(installDir, "dsh"),
				filepath.Join(installDir, "runtime", "cli", "bin", "dsh"),
				filepath.Join(installDir, "Contents", "Resources", "runtime", "cli", "bin", "dsh"),
			}
			for _, shape := range shapes {
				if resolved, ok := resolveExecutableFile(shape); ok {
					candidates = append([]executableCandidate{{Path: resolved, Source: "DSH_INSTALL_DIR"}}, candidates...)
					break
				}
			}
		}
	}
	candidates = append(candidates, dshBundleLauncherProvider()...)
	// DSH_NODE_EXECUTABLE is deliberately runtime evidence only. It is never
	// promoted to the harness CLI or executed to infer MCP capabilities.
	return uniqueCandidates(candidates)
}

func dshBundleLaunchers() []executableCandidate {
	if runtime.GOOS != "darwin" {
		return nil
	}
	bundleLauncher := "/Applications/DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh"
	if executableFile(bundleLauncher) {
		return []executableCandidate{{Path: bundleLauncher, Source: "DeepSeek Harness.app"}}
	}
	return nil
}

func uniqueCandidates(candidates []executableCandidate) []executableCandidate {
	seen := map[string]struct{}{}
	result := make([]executableCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		candidate.Path = strings.TrimSpace(candidate.Path)
		if candidate.Path == "" {
			continue
		}
		key := filepath.Clean(candidate.Path)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, candidate)
	}
	return result
}

func runtimeCandidateConfirmed(kind string, candidates []executableCandidate, selected executableCandidate) bool {
	if selected.Source == "explicit" {
		return true
	}
	if kind != "codex" {
		return len(candidates) == 1
	}
	return len(candidates) == 1 && selected.Source == "PATH"
}

func candidateSourceHint(agentName, kind string) string {
	switch {
	case kind == "hermes":
		return "PATH"
	case kind == "codex":
		return "PATH+ChatGPT.app"
	case kind == "deepseek" || isDSHIdentity(agentName):
		return "PATH+DSH_INSTALL_DIR+bundle"
	default:
		return "PATH"
	}
}

func joinCandidateSources(candidates []executableCandidate) string {
	sources := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		sources = append(sources, candidate.Source)
	}
	return strings.Join(sources, "+")
}

func isDSHIdentity(agentName string) bool {
	value := strings.ToLower(strings.TrimSpace(agentName))
	return strings.Contains(value, "dsh") || strings.Contains(value, "deepseek") || strings.Contains(value, "harness")
}

func hermesHooksManagementHelp(output string) bool {
	low := strings.ToLower(output)
	hasHook := strings.Contains(low, "hook")
	hasManagement := strings.Contains(low, "doctor") || strings.Contains(low, "accept-hooks") || strings.Contains(low, "install")
	return hasHook && hasManagement
}

func boolReason(ok bool, whenTrue, whenFalse string) string {
	if ok {
		return whenTrue
	}
	return whenFalse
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
	return probeCommandContext(ctx, binary, args...)
}

func probeCommandContext(parent context.Context, binary string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, commandProbeTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...) //nolint:gosec // binary is resolved from PATH and arguments are fixed probes.
	command.WaitDelay = 100 * time.Millisecond
	configureProbeCommand(command)
	var output bytes.Buffer
	command.Stdout = &output
	command.Stderr = &output
	if err := command.Start(); err != nil {
		return "", fmt.Errorf("%s %s: %w", binary, strings.Join(args, " "), err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- command.Wait() }()
	select {
	case err := <-waitCh:
		if err != nil {
			return output.String(), fmt.Errorf("%s %s: %w", binary, strings.Join(args, " "), err)
		}
		return output.String(), nil
	case <-ctx.Done():
		killProbeCommand(command)
		<-waitCh
		return output.String(), fmt.Errorf("command probe timed out: %s %s", binary, strings.Join(args, " "))
	}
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

func hermesEvidenceDetail(signals capabilitySignals) string {
	switch {
	case signals.HermesHooksContract && signals.VersionError == "" && strings.TrimSpace(signals.Version) != "":
		return "Hermes 可执行文件的版本探测和 `hermes hooks --help` 管理契约均通过，允许安装 A 级 hooks"
	case strings.TrimSpace(signals.BinaryPath) != "":
		detail := "已找到 Hermes 可执行文件，但版本/`hermes hooks --help` 契约尚未验证，不能判定 A 级"
		if signals.VersionError != "" {
			detail += "；版本探测失败: " + signals.VersionError
		}
		return detail
	case signals.HermesRuntime:
		return "只检测到 Hermes 运行环境变量；环境线索不是 hooks 能力证明"
	default:
		return "没有 hermes 可执行文件或运行环境证据；未尝试 hook 契约探测，不能假定 hooks 可用"
	}
}

func appendUniqueString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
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
	case strings.Contains(name, "claude"):
		return "claude"
	case name == "pi", strings.Contains(name, "pi-agent"), strings.HasPrefix(name, "pi."), strings.HasSuffix(name, ".pi"):
		return "pi"
	default:
		return "generic"
	}
}

func HermesConfigPath() string {
	if value := strings.TrimSpace(os.Getenv("HERMES_CONFIG")); value != "" {
		return value
	}
	// The Hermes installer sets HERMES_HOME and Hermes reads config.yaml from
	// there; ~/.hermes/config.yaml may be a stale file from an older install.
	if value := strings.TrimSpace(os.Getenv("HERMES_HOME")); value != "" {
		return filepath.Join(value, "config.yaml")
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
