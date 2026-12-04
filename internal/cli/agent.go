package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/adapter"
	"github.com/RayLSun/shendu/internal/domain"
	skillsvc "github.com/RayLSun/shendu/internal/skill"
	sdclient "github.com/RayLSun/shendu/pkg/client"
	"github.com/RayLSun/shendu/pkg/model"
)

type attachReport struct {
	DryRun                   bool                     `json:"dry_run"`
	Project                  adapter.ProjectAnchor    `json:"project"`
	Detection                adapter.Detection        `json:"detection"`
	BaseURL                  string                   `json:"base_url,omitempty"`
	ServerReachable          bool                     `json:"server_reachable"`
	ConnectedNow             bool                     `json:"connected_now"`
	CredentialPath           string                   `json:"credential_path,omitempty"`
	Install                  *adapter.InstallResult   `json:"install,omitempty"`
	Probe                    *domain.AgentEventResult `json:"probe,omitempty"`
	RuntimeObserved          bool                     `json:"runtime_observed"`
	RuntimeSessionMatched    bool                     `json:"runtime_session_matched"`
	RuntimeObservation       *model.AgentEventRecord  `json:"runtime_observation,omitempty"`
	RuntimeObservationReason string                   `json:"runtime_observation_reason,omitempty"`
	TestEventPolicy          string                   `json:"test_event_policy"`
	NextActions              []string                 `json:"next_actions,omitempty"`
}

func runAttach(args []string) error {
	report, asJSON, err := performAttach(args)
	if err != nil {
		return err
	}
	if asJSON {
		return printJSON(report)
	}
	printAttachReport(report)
	return nil
}

func performAttach(args []string) (attachReport, bool, error) {
	return performAttachCommand("attach", args)
}

func performAttachCommand(commandName string, args []string) (attachReport, bool, error) {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	auto := fs.Bool("auto", false, "automatically detect and install the best available adapter")
	agentNameFlag := fs.String("agent", "", "optional agent name; inferred from the current environment when possible")
	kindFlag := fs.String("kind", "", "optional agent kind override")
	baseURL := fs.String("url", "", "神都 server URL (default: $SHENDU_URL or http://127.0.0.1:8787)")
	cwd := fs.String("cwd", "", "project directory (default: current directory)")
	projectKey := fs.String("project-key", "", "explicit fallback project key")
	executableFlag := fs.String("executable", "", "explicit absolute Agent executable for capability probing")
	dryRun := fs.Bool("dry-run", false, "detect and report only; never modify configuration or send an event")
	noStart := fs.Bool("no-start", false, "do not auto-start a local server")
	asJSON := fs.Bool("json", false, "print a machine-readable report")
	if err := parseFlags(fs, args); err != nil {
		return attachReport{}, false, err
	}
	if !*auto {
		return attachReport{}, false, fmt.Errorf("%s currently requires --auto", commandName)
	}
	if fs.NArg() != 0 {
		return attachReport{}, false, fmt.Errorf("usage: shendu %s --auto [--agent NAME] [--kind KIND] [--dry-run] [--json]", commandName)
	}

	identity := resolveAgentIdentity(*agentNameFlag)
	agentName := identity.Name
	if err := adapter.ValidateAgentName(agentName); err != nil {
		return attachReport{}, false, err
	}
	kind := adapter.NormalizeKind(*kindFlag, agentName)
	anchor, err := adapter.ResolveProject(*cwd, *projectKey, "")
	if err != nil {
		return attachReport{}, false, fmt.Errorf("resolve project anchor: %w", err)
	}
	detection := adapter.DetectWithOptions(agentName, kind, adapter.DetectionOptions{
		ExplicitExecutable: *executableFlag,
		IdentityStatus:     identity.Status,
		Ambiguities:        identity.Ambiguities,
		DryRun:             *dryRun,
	})
	if identity.Status == "ambiguous" {
		detection.Warnings = append(detection.Warnings, identity.Ambiguities...)
		detection.Instructions = append(detection.Instructions, "检测到多个 Agent 品牌线索；请清理冲突环境变量，或显式使用 `--agent NAME --kind KIND`，必要时再加 `--executable /absolute/path`。")
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	initialHealth := checkServerHealth(*baseURL)
	if !*dryRun && initialHealth.Reachable && !initialHealth.Compatible {
		return attachReport{}, false, fmt.Errorf("shendu server identity check failed: %s (%s)", initialHealth.Reason, initialHealth.Detail)
	}
	report := attachReport{
		DryRun:          *dryRun,
		Project:         anchor,
		Detection:       detection,
		BaseURL:         *baseURL,
		ServerReachable: initialHealth.Compatible,
		TestEventPolicy: "session.started then session.ended: verifies authentication and the write path without creating a building or room",
		NextActions:     append([]string(nil), detection.Instructions...),
	}

	executable, err := os.Executable()
	if err != nil {
		return attachReport{}, false, err
	}
	if *dryRun {
		install, err := installedAdapterFor(ctx(), detection, true, agentName, executable)
		if err != nil {
			return attachReport{}, false, err
		}
		report.Install = install
		if install != nil && install.ConfigPath != "" {
			report.Detection.ConfigPaths = appendUnique(report.Detection.ConfigPaths, install.ConfigPath)
		}
	} else {
		if !*noStart {
			if err := ensureServer(*baseURL); err != nil {
				return attachReport{}, false, err
			}
		}
		report.ServerReachable = healthOK(*baseURL)
		cfg, connectedNow, err := ensureAgentConfig(*baseURL, agentName, kind)
		if err != nil {
			return attachReport{}, false, err
		}
		report.ConnectedNow = connectedNow
		report.CredentialPath = agentConfigPath(cfg.Name)
		probe, err := sendAttachProbe(cfg, agentName, anchor)
		if isUnauthorized(err) {
			cfg, _, _, err = connectAgent(cfg.BaseURL, agentName, kind, currentPlatform())
			if err == nil {
				probe, err = sendAttachProbe(cfg, agentName, anchor)
			}
		}
		if err != nil {
			return attachReport{}, false, fmt.Errorf("verify agent event path: %w", err)
		}
		report.Probe = &probe

		// Installation is deliberately last. A broken server, credential, or
		// event write path must never leave an Agent configured to send events
		// into a black hole.
		install, err := installedAdapterFor(ctx(), detection, false, agentName, executable)
		if err != nil {
			return attachReport{}, false, err
		}
		report.Install = install
		if install != nil && install.ConfigPath != "" {
			report.Detection.ConfigPaths = appendUnique(report.Detection.ConfigPaths, install.ConfigPath)
		}
	}
	return report, *asJSON, nil
}

// registerHostMCP runs the host's own `mcp add` when its CLI contract was
// verified; dry-run only records the command.
func registerHostMCP(result adapter.InstallResult, detection adapter.Detection, dryRun bool, args ...string) adapter.InstallResult {
	if dryRun {
		result.Description += "; " + filepath.Base(detection.RuntimeExecutable) + " " + strings.Join(args, " ")
		return result
	}
	output, err := runHostCommand(detection.RuntimeExecutable, args...)
	if err != nil {
		result.Description += "; mcp add failed: " + err.Error()
		return result
	}
	result.Description += "; " + filepath.Base(detection.RuntimeExecutable) + " " + strings.Join(args, " ") + ": " + strings.TrimSpace(strings.SplitN(output, "\n", 2)[0])
	return result
}

// runHostCommand runs the detected host executable for a management command.
func runHostCommand(binary string, args ...string) (string, error) {
	if strings.TrimSpace(binary) == "" {
		return "", errors.New("pi executable not detected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, args...)
	output, err := command.CombinedOutput()
	return string(output), err
}

// withStandingInstructions installs the host's standing-instruction block
// after a hooks adapter, so later sessions keep writing semantic events.
func withStandingInstructions(result adapter.InstallResult, detection adapter.Detection, dryRun bool) (*adapter.InstallResult, error) {
	path := adapter.StandingInstructionsPath(detection.Kind)
	if path == "" {
		return &result, nil
	}
	instructions, err := adapter.InstallStandingInstructions(path, dryRun)
	if err != nil {
		return nil, err
	}
	result.Changed = result.Changed || instructions.Changed
	result.InstructionsPath = path
	if result.BackupPath == "" {
		result.BackupPath = instructions.BackupPath
	}
	result.Description = result.Description + "; standing instructions -> " + path
	return &result, nil
}

func installedAdapterFor(ctx context.Context, detection adapter.Detection, dryRun bool, agentName, executable string) (*adapter.InstallResult, error) {
	if detection.Adapter == "codex-mcp" && evidenceAvailable(detection, "mcp_cli") && strings.TrimSpace(detection.RuntimeExecutable) != "" {
		if len(detection.Ambiguities) > 0 && !dryRun {
			return nil, nil
		}
		installCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		result, err := adapter.InstallCodexMCPWithBinary(installCtx, detection.RuntimeExecutable, executable, agentName, dryRun)
		if err != nil {
			return nil, err
		}
		return &result, nil
	}
	if !detection.AutoInstall {
		return nil, nil
	}

	switch detection.Adapter {
	case "hermes-hooks":
		configPath := ""
		if len(detection.ConfigPaths) > 0 {
			configPath = detection.ConfigPaths[0]
		}
		result, err := adapter.InstallHermesHooks(configPath, agentName, executable, dryRun)
		if err != nil {
			return nil, err
		}
		return withStandingInstructions(result, detection, dryRun)
	case "codex-hooks":
		result, err := adapter.InstallCodexHooks(adapter.CodexHooksPath(), agentName, executable, dryRun)
		if err != nil {
			return nil, err
		}
		return withStandingInstructions(result, detection, dryRun)
	case "dsh-hooks":
		hooksPath := filepath.Join(configDir(), "dsh", "hooks.json")
		result, err := adapter.InstallDSHHooks(hooksPath, adapter.DSHPatchPath(), agentName, executable, dryRun)
		if err != nil {
			return nil, err
		}
		return withStandingInstructions(result, detection, dryRun)
	case "claude-hooks":
		result, err := adapter.InstallClaudeHooks(adapter.ClaudeSettingsPath(), agentName, executable, dryRun)
		if err != nil {
			return nil, err
		}
		if evidenceAvailable(detection, "mcp_cli") {
			result = registerHostMCP(result, detection, dryRun, "mcp", "add", "shendu", "--", executable, "mcp", "--agent", agentName)
		}
		return withStandingInstructions(result, detection, dryRun)
	case "pi-extension":
		result, err := adapter.InstallPiExtension(adapter.PiExtensionDir(), executable, agentName, dryRun)
		if err != nil {
			return nil, err
		}
		result = registerHostMCP(result, detection, dryRun, adapter.PiMCPAddArgs(executable, agentName)...)
		return withStandingInstructions(result, detection, dryRun)
	default:
		return nil, fmt.Errorf("unsupported auto-install adapter %q", detection.Adapter)
	}
}

func evidenceAvailable(detection adapter.Detection, capability string) bool {
	for _, evidence := range detection.Evidence {
		if evidence.Capability == capability {
			return evidence.Available
		}
	}
	return false
}

func printAttachReport(report attachReport) {
	fmt.Printf("项目: %s\n", report.Project.Title)
	fmt.Printf("项目锚点: %s [%s]\n", report.Project.ProjectKey, report.Project.Source)
	printDetectionReport(report.Detection)
	if report.Install != nil {
		if report.Install.ConfigPath != "" {
			fmt.Printf("配置文件: %s\n", report.Install.ConfigPath)
		}
		if report.Install.BackupPath != "" {
			fmt.Printf("配置备份: %s\n", report.Install.BackupPath)
		}
		if report.Install.Changed {
			fmt.Println("配置动作: 需要更新")
		} else {
			fmt.Println("配置动作: 已是最新或无需更新")
		}
		for _, command := range report.Install.Commands {
			fmt.Printf("命令: %s\n", command)
		}
	}
	fmt.Printf("服务可达: %v\n", report.ServerReachable)
	if report.DryRun {
		fmt.Println("dry-run: 未修改任何配置，未连接服务，未发送真实事件。")
	} else {
		fmt.Printf("凭证: %s\n", report.CredentialPath)
		if report.ConnectedNow {
			fmt.Println("连接: 已签发新凭证")
		} else {
			fmt.Println("连接: 复用已有凭证")
		}
		if report.Probe != nil {
			fmt.Printf("事件验证: %s accepted (replay=%v)，未创建建筑或房间\n", report.Probe.EventType, report.Probe.Replay)
		}
	}
	for _, warning := range report.Detection.Warnings {
		fmt.Printf("警告: %s\n", warning)
	}
	for _, action := range report.NextActions {
		fmt.Printf("下一步: %s\n", action)
	}
}

func printDetectionReport(detection adapter.Detection) {
	fmt.Printf("Agent: %s (%s)\n", detection.AgentName, detection.Kind)
	if detection.IdentityStatus != "" {
		fmt.Printf("身份状态: %s\n", detection.IdentityStatus)
	}
	if detection.RuntimeExecutable != "" {
		fmt.Printf("当前 runtime 候选: %s (%s)\n", detection.RuntimeExecutable, detection.RuntimeSource)
	}
	if detection.AgentVersion != "" {
		fmt.Printf("Agent 版本: %s\n", detection.AgentVersion)
	}
	fmt.Printf("接入级别: %s (%s)\n", detection.Level, detection.Adapter)
	fmt.Printf("自动安装: %v\n", detection.AutoInstall)
	if len(detection.Capabilities) > 0 {
		fmt.Printf("能力: %s\n", strings.Join(detection.Capabilities, ", "))
	}
	if len(detection.TransportModes) > 0 {
		fmt.Printf("传输/采集方式: %s\n", strings.Join(detection.TransportModes, ", "))
	}
	if len(detection.ConfigPaths) > 0 {
		fmt.Printf("候选配置路径: %s\n", strings.Join(detection.ConfigPaths, ", "))
	}
	for _, evidence := range detection.Evidence {
		status := "不可用"
		if !evidence.Attempted && !evidence.Available {
			status = "未尝试"
		} else if evidence.Available {
			status = "可用"
		}
		detail := strings.TrimSpace(evidence.Detail)
		if detail == "" {
			detail = "-"
		}
		state := ""
		if evidence.Stage != "" || evidence.Reason != "" {
			state = fmt.Sprintf(" [stage=%s reason=%s]", evidence.Stage, evidence.Reason)
		}
		fmt.Printf("能力证据[%s]: %s (%s) - %s%s\n", status, evidence.Capability, evidence.Source, detail, state)
	}
	for _, ambiguity := range detection.Ambiguities {
		fmt.Printf("无法确定: %s\n", ambiguity)
	}
	if len(detection.AutoCoveredEvents) == 0 {
		fmt.Println("自动覆盖事件: 无（需要宿主主动调用神都工具）")
	} else {
		fmt.Printf("自动覆盖事件: %s\n", strings.Join(detection.AutoCoveredEvents, ", "))
	}
	for _, unsupported := range detection.UnsupportedParts {
		fmt.Printf("无法自动覆盖: %s\n", unsupported)
	}
	for _, warning := range detection.Warnings {
		fmt.Printf("警告: %s\n", warning)
	}
}

type initReport struct {
	attachReport
	Status       string           `json:"status"`
	Doctor       doctorReport     `json:"doctor"`
	Verification initVerification `json:"verification"`
}

type initVerification struct {
	ServerReachable       bool              `json:"server_reachable"`
	CredentialIssued      bool              `json:"credential_issued"`
	Credentialed          bool              `json:"credentialed"`
	Authenticated         bool              `json:"authenticated"`
	WriteProbeOK          bool              `json:"write_probe_ok"`
	AdapterConfigured     bool              `json:"adapter_configured"`
	AdapterTrusted        bool              `json:"adapter_trusted"`
	RuntimeObserved       bool              `json:"runtime_observed"`
	RuntimeSessionMatched bool              `json:"runtime_session_matched"`
	RuntimeReason         string            `json:"runtime_reason,omitempty"`
	MCP                   map[string]string `json:"mcp,omitempty"`
}

func runInit(args []string) error {
	report, asJSON, err := performAttachCommand("init", args)
	if err != nil {
		return err
	}
	doctor := buildDoctorReportForDetection(report.Detection, report.BaseURL)
	if !report.DryRun && report.ServerReachable {
		observation := fetchRuntimeObservation(report)
		report.RuntimeObserved = observation.Observed
		report.RuntimeSessionMatched = observation.SessionMatched
		report.RuntimeObservation = observation.Event
		report.RuntimeObservationReason = observation.Reason
	} else if report.DryRun {
		report.RuntimeObservationReason = "deferred_dry_run"
	}
	status := initStatus(report)
	report.NextActions = initNextActions(report, status)
	result := initReport{
		attachReport: report,
		Status:       status,
		Doctor:       doctor,
		Verification: buildInitVerification(report, doctor),
	}
	if asJSON {
		return printJSON(result)
	}
	printInitReport(result)
	return nil
}

// runtimeEventAdapter maps an installed adapter to the adapter name its
// hooks stamp on events. DSH hooks run through `shendu hook codex`, so their
// events carry the codex adapter name.
func runtimeEventAdapter(installed string) string {
	if installed == "dsh-hooks" || installed == "claude-hooks" || installed == "pi-extension" {
		return "codex-hooks"
	}
	return installed
}

func initStatus(report attachReport) string {
	detection := report.Detection
	if detection.Adapter == "agent-mcp-manual" {
		return "manual_mcp_required"
	}
	if detection.Adapter == "codex-hooks" {
		if report.Install != nil && report.Install.Changed {
			return "restart_required"
		}
		if !hooksTrusted(detection) {
			return "trust_required"
		}
		if !report.RuntimeObserved || !report.RuntimeSessionMatched {
			return "verification_required"
		}
		return "ready"
	}
	if detection.Adapter == "hermes-hooks" || detection.Adapter == "dsh-hooks" || detection.Adapter == "claude-hooks" || detection.Adapter == "pi-extension" {
		if report.Install != nil && report.Install.Changed {
			return "restart_required"
		}
		if !report.RuntimeObserved || !report.RuntimeSessionMatched {
			return "verification_required"
		}
		return "ready"
	}
	if detection.Kind == "generic" && (detection.IdentityStatus == "" || detection.IdentityStatus == "unknown" || detection.IdentityStatus == "ambiguous") {
		return "identity_required"
	}
	if detection.Level == adapter.LevelC {
		return "manual_mcp_required"
	}
	if detection.Level == adapter.LevelB {
		return "wrapped_process_required"
	}
	return "verification_required"
}

func hooksTrusted(detection adapter.Detection) bool {
	for _, evidence := range detection.Evidence {
		if evidence.Capability == "hooks_trust" {
			return evidence.Available
		}
	}
	return false
}

func initNextActions(report attachReport, status string) []string {
	actions := append([]string(nil), report.Detection.Instructions...)
	switch status {
	case "identity_required":
		actions = append(actions,
			"未识别到当前 Agent 的可执行入口；请提供真实启动命令，或配置神都 MCP。不要猜测 Agent 名称或类型。",
			"如果接受 B 级兜底，请使用 `shendu run` 重新启动该 Agent 会话。",
		)
	case "restart_required":
		actions = append(actions, "配置已安装；请新建 Agent 会话，让新的 hooks 或 MCP 配置生效。")
	case "verification_required":
		actions = append(actions,
			"配置存在不等于运行时会执行；请在全新的 Agent 会话中完成一次真实任务，使对应 hooks 产生新鲜事件。",
			"收到匹配当前 agent/adapter 的 runtime event 后，再运行一次 `shendu init --auto --json`；不要仅为刷新状态而反复 init。",
		)
		if report.RuntimeObserved && !report.RuntimeSessionMatched {
			actions = append(actions, "已收到 runtime event，但当前 session 无法绑定；请从目标 Agent 当前会话的 Shell 中执行 init，或确认宿主暴露了对应 session id。")
		}
	case "trust_required":
		actions = append(actions, "请在当前 Agent 宿主中审查并批准神都 hooks；不要手工伪造 trusted 状态。")
	case "manual_mcp_required":
		actions = append(actions, "按报告中的 MCP 阶段逐项验证：help、配置安装、initialize、tools/list、tools/call、事件到达。")
	case "wrapped_process_required":
		actions = append(actions, "如果该 Agent 没有原生 hooks 或 MCP，请用 `shendu run` 作为父进程重新启动。")
	case "ready":
		actions = append(actions, "初始化完成；后续任务可通过神都 CLI 或 MCP 主动上报。")
	}
	return actions
}

func printInitReport(report initReport) {
	fmt.Printf("初始化状态: %s\n", report.Status)
	printAttachReport(report.attachReport)
	fmt.Printf("Verification: credential=%v authenticated=%v write_probe=%v adapter_configured=%v trusted=%v runtime_observed=%v session_matched=%v\n",
		report.Verification.Credentialed,
		report.Verification.Authenticated,
		report.Verification.WriteProbeOK,
		report.Verification.AdapterConfigured,
		report.Verification.AdapterTrusted,
		report.Verification.RuntimeObserved,
		report.Verification.RuntimeSessionMatched,
	)
	if len(report.Verification.MCP) > 0 {
		fmt.Printf("MCP 阶段: %v\n", report.Verification.MCP)
	}
	if report.Doctor.Error != "" {
		fmt.Printf("Doctor 诊断: %s\n", report.Doctor.Error)
	}
}

func runSkill(args []string) error {
	if len(args) == 0 || args[0] != "install" {
		return errors.New("usage: shendu skill install --agent NAME [--target-dir DIR] [--dry-run] [--json]")
	}
	fs := flag.NewFlagSet("skill install", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentName := fs.String("agent", "", "agent name")
	targetDir := fs.String("target-dir", "", "explicit agent skill directory")
	dryRun := fs.Bool("dry-run", false, "print the installation result without writing files")
	force := fs.Bool("force", false, "overwrite an unmanaged skill file")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: shendu skill install --agent NAME [--target-dir DIR] [--dry-run] [--json]")
	}
	if strings.TrimSpace(*agentName) == "" && strings.TrimSpace(*targetDir) == "" {
		return errors.New("skill install requires --agent or --target-dir")
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	result, err := skillsvc.Install(*agentName, *targetDir, executable, *dryRun, *force)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(result)
	}
	fmt.Printf("技能目录: %s\n", result.TargetDir)
	fmt.Printf("技能文件: %s\n", result.Path)
	if result.DryRun {
		fmt.Println("dry-run: 未写入技能文件。")
	} else if result.Changed {
		fmt.Println("技能安装: 已更新")
	} else {
		fmt.Println("技能安装: 已是最新")
	}
	return nil
}

type doctorReport struct {
	Detection       adapter.Detection `json:"detection"`
	ServerReachable bool              `json:"server_reachable"`
	CredentialFound bool              `json:"credential_found"`
	Authenticated   bool              `json:"authenticated"`
	CredentialPath  string            `json:"credential_path,omitempty"`
	// MCPInitializedAt is set once a real host has completed the MCP
	// handshake with `shendu mcp` for this agent; nil means not observed.
	MCPInitializedAt *time.Time `json:"mcp_initialized_at,omitempty"`
	Error            string     `json:"error,omitempty"`
}

func runDoctor(args []string) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentNameFlag := fs.String("agent", "", "agent name")
	kindFlag := fs.String("kind", "", "agent kind override")
	executableFlag := fs.String("executable", "", "explicit absolute Agent executable for capability probing")
	baseURL := fs.String("url", "", "神都 server URL")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	identity := resolveAgentIdentity(*agentNameFlag)
	agentName := identity.Name
	if err := adapter.ValidateAgentName(agentName); err != nil {
		return err
	}
	kind := adapter.NormalizeKind(*kindFlag, agentName)
	report := buildDoctorReport(agentName, kind, *baseURL, *executableFlag, identity)
	if *asJSON {
		return printJSON(report)
	}
	printDetectionReport(report.Detection)
	fmt.Printf("服务可达: %v\n", report.ServerReachable)
	fmt.Printf("凭证存在: %v\n", report.CredentialFound)
	fmt.Printf("认证有效: %v\n", report.Authenticated)
	fmt.Printf("凭证路径: %s\n", report.CredentialPath)
	if report.MCPInitializedAt != nil {
		fmt.Printf("MCP 握手已由宿主完成: %s\n", report.MCPInitializedAt.Format(time.RFC3339))
	} else {
		fmt.Println("MCP 握手已由宿主完成: 否（尚未观察到宿主拉起 shendu mcp）")
	}
	if report.Error != "" {
		fmt.Printf("诊断: %s\n", report.Error)
	}
	for _, instruction := range report.Detection.Instructions {
		fmt.Printf("下一步: %s\n", instruction)
	}
	return nil
}

func buildDoctorReport(agentName, kind, baseURL, executable string, identity agentIdentity) doctorReport {
	detection := adapter.DetectWithOptions(agentName, kind, adapter.DetectionOptions{
		ExplicitExecutable: executable,
		IdentityStatus:     identity.Status,
		Ambiguities:        identity.Ambiguities,
	})
	return buildDoctorReportForDetection(detection, baseURL)
}

func buildDoctorReportForDetection(detection adapter.Detection, baseURL string) doctorReport {
	agentName := detection.AgentName
	report := doctorReport{
		Detection:       detection,
		ServerReachable: healthOK(baseURL),
		CredentialPath:  agentConfigPath(agentName),
	}
	cfg, err := loadAgent(agentName, baseURL)
	if err == nil {
		report.CredentialFound = cfg.Token != ""
		if report.ServerReachable {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, authErr := sdclient.New(cfg.BaseURL, cfg.Token).Me(ctx)
			cancel()
			report.Authenticated = authErr == nil
			if authErr != nil {
				report.Error = authErr.Error()
			}
		}
	} else {
		report.Error = err.Error()
	}
	if at, ok := readMCPInitialized(agentName); ok {
		report.MCPInitializedAt = &at
	}
	return report
}

func runAgentProcess(args []string) error {
	flagArgs, commandArgs := splitRunArgs(args)
	if len(commandArgs) == 0 {
		return errors.New("usage: shendu run --agent NAME --name DISPLAY -- <command...>")
	}
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentNameFlag := fs.String("agent", "", "agent name")
	kindFlag := fs.String("kind", "", "agent kind override")
	displayName := fs.String("name", "", "human-readable display name")
	baseURL := fs.String("url", "", "神都 server URL")
	cwd := fs.String("cwd", "", "project directory (default: current directory)")
	projectKey := fs.String("project-key", "", "explicit fallback project key")
	noStart := fs.Bool("no-start", false, "do not auto-start a local server")
	if err := parseFlags(fs, flagArgs); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: shendu run --agent NAME --name DISPLAY -- <command...>")
	}
	agentName := resolveAgentName(*agentNameFlag)
	if err := adapter.ValidateAgentName(agentName); err != nil {
		return err
	}
	kind := adapter.NormalizeKind(*kindFlag, agentName)
	anchor, err := adapter.ResolveProject(*cwd, *projectKey, *displayName)
	if err != nil {
		return err
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	if !*noStart {
		if err := ensureServer(*baseURL); err != nil {
			return err
		}
	}
	cfg, _, err := ensureAgentConfig(*baseURL, agentName, kind)
	if err != nil {
		return err
	}
	sessionID := "run-" + domain.NewID()
	turnID := "process"
	if err := sendStandardEvent(cfg, agentName, "process-wrapper", anchor, sessionID, "", model.AgentEventSessionStarted, nil); err != nil {
		return fmt.Errorf("record wrapped process start: %w", err)
	}

	command := exec.Command(commandArgs[0], commandArgs[1:]...) //nolint:gosec // command and arguments are intentionally passed without a shell.
	command.Stdin = os.Stdin
	command.Stdout = os.Stdout
	command.Stderr = os.Stderr
	command.Env = withEnv(os.Environ(), map[string]string{
		"SHENDU_AGENT": agentName,
		"SHENDU_URL":   cfg.BaseURL,
	})
	if err := command.Start(); err != nil {
		_ = sendStandardEvent(cfg, agentName, "process-wrapper", anchor, sessionID, "", model.AgentEventSessionEnded, map[string]any{"error": err.Error()})
		return fmt.Errorf("start wrapped command: %w", err)
	}
	startedAt := time.Now().UTC()
	if err := sendStandardEvent(cfg, agentName, "process-wrapper", anchor, sessionID, turnID, model.AgentEventTurnStarted, map[string]any{
		"summary":    "进程包装器启动: " + commandArgs[0],
		"command":    commandArgs,
		"started_at": startedAt,
	}); err != nil {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
		_ = sendStandardEvent(cfg, agentName, "process-wrapper", anchor, sessionID, "", model.AgentEventSessionEnded, map[string]any{"error": err.Error()})
		return fmt.Errorf("record wrapped process turn: %w", err)
	}

	waitErr := command.Wait()
	exitCode := 0
	if waitErr != nil {
		exitCode = 1
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) && exitErr.ExitCode() >= 0 {
			exitCode = exitErr.ExitCode()
		}
	}
	summary := "包装进程正常退出"
	if exitCode != 0 {
		summary = fmt.Sprintf("包装进程退出码 %d", exitCode)
	}
	if err := sendStandardEvent(cfg, agentName, "process-wrapper", anchor, sessionID, turnID, model.AgentEventTurnCompleted, map[string]any{
		"summary":   summary,
		"exit_code": exitCode,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "warning: record wrapped process completion:", err)
	}
	if err := sendStandardEvent(cfg, agentName, "process-wrapper", anchor, sessionID, "", model.AgentEventSessionEnded, map[string]any{"exit_code": exitCode}); err != nil {
		fmt.Fprintln(os.Stderr, "warning: close wrapped process session:", err)
	}
	if waitErr != nil {
		return &exitCodeError{code: exitCode, err: waitErr}
	}
	return nil
}

func runPiHook(args []string) error { return runCodexHook(args) }

func runHook(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: shendu hook <hermes|codex> --agent NAME --event EVENT")
	}
	switch args[0] {
	case "hermes":
		return runHermesHook(args[1:])
	case "codex":
		return runCodexHook(args[1:])
	case "pi":
		return runPiHook(args[1:])
	default:
		return fmt.Errorf("unsupported hook adapter %q", args[0])
	}
}

func runHermesHook(args []string) error {
	fs := flag.NewFlagSet("hook hermes", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentNameFlag := fs.String("agent", "hermes", "agent name")
	eventName := fs.String("event", "", "Hook event name")
	_ = fs.String("managed-by", "", "internal managed hook marker")
	baseURL := fs.String("url", "", "神都 server URL")
	cwd := fs.String("cwd", "", "project directory override")
	projectKey := fs.String("project-key", "", "explicit fallback project key")
	asJSON := fs.Bool("json", false, "print JSON result")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if err := adapter.ValidateAgentName(*agentNameFlag); err != nil {
		return err
	}
	if strings.TrimSpace(*eventName) == "" {
		return errors.New("hook event is required")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, (8<<20)+1))
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		return errors.New("Hermes hook payload exceeds 8 MiB")
	}
	input, err := adapter.ParseHermesHookInput(data)
	if err != nil {
		return err
	}
	resolveCWD := firstNonEmpty(*cwd, input.CWD)
	if adapter.IsInternalAgentPath(resolveCWD) {
		if *asJSON {
			return printJSON(map[string]any{"ignored": true, "reason": "internal_agent_path", "event": *eventName})
		}
		return nil
	}
	anchor, err := adapter.ResolveProject(resolveCWD, *projectKey, "")
	if err != nil {
		return err
	}
	event, ignored, err := adapter.TranslateHermesHook(*eventName, input, anchor, *agentNameFlag)
	if err != nil {
		return err
	}
	if ignored {
		if *asJSON {
			return printJSON(map[string]any{"ignored": true, "event": *eventName})
		}
		return nil
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	serverErr := ensureServer(*baseURL)
	var cfg agentConfig
	if serverErr == nil {
		cfg, _, serverErr = ensureAgentConfig(*baseURL, *agentNameFlag, "hermes")
	}
	return finishHookEvent(*baseURL, *agentNameFlag, cfg.Token, event, serverErr, *asJSON)
}

// finishHookEvent delivers or spools a translated hook event. A hook must
// never fail the host lifecycle because the server is down; the event is
// kept on disk and the hook exits cleanly.
func finishHookEvent(baseURL, agentName, token string, event model.AgentEvent, serverErr error, asJSON bool) error {
	result, spooled, err := deliverAgentEvent(baseURL, agentName, token, event, serverErr)
	if err != nil {
		return err
	}
	if spooled {
		if asJSON {
			return printJSON(map[string]any{"spooled": true, "event_id": event.EventID, "event_type": event.EventType})
		}
		return nil
	}
	if asJSON {
		return printJSON(result)
	}
	return nil
}

func runCodexHook(args []string) error {
	fs := flag.NewFlagSet("hook codex", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentNameFlag := fs.String("agent", "codex", "agent name")
	eventName := fs.String("event", "", "Codex lifecycle event name")
	_ = fs.String("managed-by", "", "internal managed hook marker")
	baseURL := fs.String("url", "", "神都 server URL")
	cwd := fs.String("cwd", "", "project directory override")
	projectKey := fs.String("project-key", "", "explicit fallback project key")
	asJSON := fs.Bool("json", false, "print JSON result")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if err := adapter.ValidateAgentName(*agentNameFlag); err != nil {
		return err
	}
	if strings.TrimSpace(*eventName) == "" {
		return errors.New("hook event is required")
	}
	data, err := io.ReadAll(io.LimitReader(os.Stdin, (8<<20)+1))
	if err != nil {
		return err
	}
	if len(data) > 8<<20 {
		return errors.New("Codex hook payload exceeds 8 MiB")
	}
	input, err := adapter.ParseCodexHookInput(data)
	if err != nil {
		return err
	}
	resolveCWD := firstNonEmpty(*cwd, input.CWD)
	if adapter.IsInternalAgentPath(resolveCWD) {
		if *asJSON {
			return printJSON(map[string]any{"ignored": true, "reason": "internal_agent_path", "event": *eventName})
		}
		return nil
	}
	anchor, err := adapter.ResolveProject(resolveCWD, *projectKey, "")
	if err != nil {
		return err
	}
	event, err := adapter.TranslateCodexHook(*eventName, input, anchor, *agentNameFlag)
	if err != nil {
		return err
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	serverErr := ensureServer(*baseURL)
	var cfg agentConfig
	if serverErr == nil {
		cfg, _, serverErr = ensureAgentConfig(*baseURL, *agentNameFlag, "codex")
	}
	return finishHookEvent(*baseURL, *agentNameFlag, cfg.Token, event, serverErr, *asJSON)
}

func runProject(args []string) error {
	if len(args) == 0 {
		return errors.New("project requires link or links")
	}
	switch args[0] {
	case "link":
		fs := flag.NewFlagSet("project link", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		agentName := fs.String("agent", "", "optional connected agent name")
		kind := fs.String("kind", "", "agent kind override")
		baseURL := fs.String("url", "", "神都 server URL")
		cwd := fs.String("cwd", "", "project directory")
		projectKey := fs.String("project-key", "", "explicit fallback project key")
		taskID := fs.String("task-id", "", "existing task ID to link")
		title := fs.String("title", "", "building title")
		summary := fs.String("summary", "", "building summary")
		district := fs.String("district", "", "city district")
		scale := fs.String("scale", "", "building scale")
		noStart := fs.Bool("no-start", false, "do not auto-start a local server")
		asJSON := fs.Bool("json", false, "print JSON")
		if err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*agentName) != "" {
			if err := adapter.ValidateAgentName(*agentName); err != nil {
				return err
			}
		}
		anchor, err := adapter.ResolveProject(*cwd, *projectKey, *title)
		if err != nil {
			return err
		}
		*baseURL = strings.TrimRight(*baseURL, "/")
		if *baseURL == "" {
			*baseURL = defaultBaseURLEnv()
		}
		if !*noStart {
			if err := ensureServer(*baseURL); err != nil {
				return err
			}
		}
		apiClient, err := projectClient(*baseURL, *agentName, *kind)
		if err != nil {
			return err
		}
		link, err := apiClient.LinkProject(context.Background(), model.ProjectLinkRequest{
			ProjectKey: anchor.ProjectKey, TaskID: *taskID, RootPath: anchor.Root,
			CanonicalRemote: anchor.CanonicalRemote, Title: anchor.Title,
			Summary: *summary, District: *district, Scale: *scale,
		})
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(link)
		}
		fmt.Printf("项目已关联: %s\n任务/建筑: %s\n", link.ProjectKey, link.TaskID)
		return nil
	case "links":
		fs := flag.NewFlagSet("project links", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		agentName := fs.String("agent", "", "optional connected agent name")
		kind := fs.String("kind", "", "agent kind override")
		baseURL := fs.String("url", "", "神都 server URL")
		asJSON := fs.Bool("json", false, "print JSON")
		if err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		if strings.TrimSpace(*agentName) != "" {
			if err := adapter.ValidateAgentName(*agentName); err != nil {
				return err
			}
		}
		*baseURL = strings.TrimRight(*baseURL, "/")
		if *baseURL == "" {
			*baseURL = defaultBaseURLEnv()
		}
		if err := ensureServer(*baseURL); err != nil {
			return err
		}
		apiClient, err := projectClient(*baseURL, *agentName, *kind)
		if err != nil {
			return err
		}
		links, err := apiClient.ListProjectLinks(context.Background())
		if err != nil {
			return err
		}
		if *asJSON {
			return printJSON(map[string]any{"project_links": links})
		}
		for _, link := range links {
			fmt.Printf("%s  ->  %s  %s\n", link.ProjectKey, link.TaskID, link.Title)
		}
		return nil
	default:
		return fmt.Errorf("unknown project subcommand %q", args[0])
	}
}

func runEvent(args []string) error {
	if len(args) == 0 || args[0] != "send" {
		return errors.New("usage: shendu event send --agent NAME --file - [--json]")
	}
	fs := flag.NewFlagSet("event send", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentName := fs.String("agent", "", "agent name")
	kind := fs.String("kind", "", "agent kind override")
	baseURL := fs.String("url", "", "神都 server URL")
	file := fs.String("file", "-", "event JSON file, or - for stdin")
	idempotencyKey := fs.String("idempotency-key", "", "override event idempotency key")
	noStart := fs.Bool("no-start", false, "do not auto-start a local server")
	asJSON := fs.Bool("json", false, "print JSON result")
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	*agentName = resolveAgentName(*agentName)
	if err := adapter.ValidateAgentName(*agentName); err != nil {
		return err
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	var data []byte
	var err error
	if *file == "-" {
		data, err = io.ReadAll(io.LimitReader(os.Stdin, (16<<20)+1))
		if err == nil && len(data) > 16<<20 {
			err = errors.New("event JSON exceeds 16 MiB")
		}
	} else {
		data, err = os.ReadFile(*file)
	}
	if err != nil {
		return err
	}
	var event model.AgentEvent
	if err := json.Unmarshal(data, &event); err != nil {
		return fmt.Errorf("parse agent event: %w", err)
	}
	if strings.TrimSpace(*idempotencyKey) != "" {
		event.IdempotencyKey = strings.TrimSpace(*idempotencyKey)
	}
	if !*noStart {
		if err := ensureServer(*baseURL); err != nil {
			return err
		}
	}
	cfg, _, err := ensureAgentConfig(*baseURL, *agentName, adapter.NormalizeKind(*kind, *agentName))
	if err != nil {
		return err
	}
	result, err := sdclient.New(cfg.BaseURL, cfg.Token).SendAgentEvent(context.Background(), event)
	if err != nil {
		return err
	}
	if *asJSON {
		return printJSON(result)
	}
	fmt.Printf("事件已接受: %s (%s)\n", result.EventType, result.EventID)
	return nil
}

func projectClient(baseURL, agentName, kind string) (*sdclient.Client, error) {
	if strings.TrimSpace(agentName) == "" {
		return sdclient.New(baseURL, ""), nil
	}
	cfg, err := loadAgent(agentName, baseURL)
	if err != nil {
		return nil, err
	}
	_ = adapter.NormalizeKind(kind, agentName)
	return sdclient.New(cfg.BaseURL, cfg.Token), nil
}

func sendAttachProbe(cfg agentConfig, agentName string, anchor adapter.ProjectAnchor) (domain.AgentEventResult, error) {
	hostID := adapter.HostID()
	sessionID := "attach-probe:" + safeName(agentName) + ":" + hostID
	client := sdclient.New(cfg.BaseURL, cfg.Token)
	startPayload := map[string]any{"purpose": "verify authentication and write path only"}
	key, err := adapter.IdempotencyKeyWithPayload(agentName, "attach-probe", hostID, sessionID, "", model.AgentEventSessionStarted, startPayload)
	if err != nil {
		return domain.AgentEventResult{}, err
	}
	started, err := client.SendAgentEvent(context.Background(), model.AgentEvent{
		SchemaVersion:  "1.0",
		EventID:        adapter.EventID(key),
		IdempotencyKey: key,
		EventType:      model.AgentEventSessionStarted,
		OccurredAt:     time.Now().UTC(),
		Source: model.AgentEventSource{
			Adapter:  "attach-probe",
			Agent:    agentName,
			HostID:   hostID,
			Platform: currentPlatform(),
		},
		Workspace: adapter.WorkspaceFromAnchor(anchor),
		Session:   model.AgentEventSession{ExternalSessionID: sessionID},
		Payload:   startPayload,
	})
	if err != nil {
		return domain.AgentEventResult{}, err
	}

	endPayload := map[string]any{"purpose": "close attach probe session", "status": "completed"}
	endKey, err := adapter.IdempotencyKeyWithPayload(agentName, "attach-probe", hostID, sessionID, "", model.AgentEventSessionEnded, endPayload)
	if err != nil {
		return domain.AgentEventResult{}, err
	}
	if _, err := client.SendAgentEvent(context.Background(), model.AgentEvent{
		SchemaVersion:  "1.0",
		EventID:        adapter.EventID(endKey),
		IdempotencyKey: endKey,
		EventType:      model.AgentEventSessionEnded,
		OccurredAt:     time.Now().UTC(),
		Source: model.AgentEventSource{
			Adapter:  "attach-probe",
			Agent:    agentName,
			HostID:   hostID,
			Platform: currentPlatform(),
		},
		Workspace: adapter.WorkspaceFromAnchor(anchor),
		Session:   model.AgentEventSession{ExternalSessionID: sessionID},
		Payload:   endPayload,
	}); err != nil {
		return domain.AgentEventResult{}, fmt.Errorf("close attach probe session: %w", err)
	}
	return started, nil
}

func standardEventIdempotencyKey(agentName, adapterName, hostID, sessionID, turnID, eventType string, payload map[string]any) (string, error) {
	return adapter.IdempotencyKeyWithPayload(agentName, adapterName, hostID, sessionID, turnID, eventType, payload)
}

func sendStandardEvent(cfg agentConfig, agentName, adapterName string, anchor adapter.ProjectAnchor, sessionID, turnID, eventType string, payload map[string]any) error {
	hostID := adapter.HostID()
	key, err := standardEventIdempotencyKey(agentName, adapterName, hostID, sessionID, turnID, eventType, payload)
	if err != nil {
		return err
	}
	event := model.AgentEvent{
		SchemaVersion:  "1.0",
		EventID:        adapter.EventID(key),
		IdempotencyKey: key,
		EventType:      eventType,
		OccurredAt:     time.Now().UTC(),
		Source: model.AgentEventSource{
			Adapter:  adapterName,
			Agent:    agentName,
			HostID:   hostID,
			Platform: currentPlatform(),
		},
		Workspace: adapter.WorkspaceFromAnchor(anchor),
		Session: model.AgentEventSession{
			ExternalSessionID: sessionID,
			ExternalTurnID:    turnID,
		},
		Payload: payload,
	}
	_, _, err = deliverAgentEvent(cfg.BaseURL, agentName, cfg.Token, event, nil)
	return err
}

func connectAgent(baseURL, name, kind, platform string) (agentConfig, domain.AgentConnectResponse, string, error) {
	name = firstNonEmpty(name, "generic")
	if err := adapter.ValidateAgentName(name); err != nil {
		return agentConfig{}, domain.AgentConnectResponse{}, "", err
	}
	kind = adapter.NormalizeKind(kind, name)
	platform = firstNonEmpty(platform, currentPlatform())
	req := domain.AgentConnectRequest{Name: name, Kind: kind, Platform: platform}
	var response domain.AgentConnectResponse
	if err := doJSON("POST", baseURL+"/api/v1/agents/connect", "", "", req, &response); err != nil {
		return agentConfig{}, domain.AgentConnectResponse{}, "", err
	}
	if strings.TrimSpace(response.BaseURL) == "" {
		response.BaseURL = baseURL
	}
	cfg := agentConfig{
		AgentID: response.Agent.ID, Name: response.Agent.Name, Kind: response.Agent.Kind,
		BaseURL: strings.TrimRight(response.BaseURL, "/"), Token: response.Token, CreatedAt: time.Now().UTC(),
	}
	path, err := saveAgentConfig(cfg)
	if err != nil {
		return agentConfig{}, domain.AgentConnectResponse{}, "", err
	}
	return cfg, response, path, nil
}

func ensureAgentConfig(baseURL, name, kind string) (agentConfig, bool, error) {
	if cfg, err := loadAgent(name, baseURL); err == nil && strings.TrimSpace(cfg.Token) != "" {
		cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
		return cfg, false, nil
	}
	cfg, _, _, err := connectAgent(baseURL, name, kind, currentPlatform())
	if err != nil {
		return agentConfig{}, false, err
	}
	return cfg, true, nil
}

func isUnauthorized(err error) bool {
	var httpErr *sdclient.HTTPError
	return errors.As(err, &httpErr) && httpErr.StatusCode == 401
}

type agentIdentity struct {
	Name        string
	Status      string
	Ambiguities []string
}

func resolveAgentIdentity(explicit string) agentIdentity {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return agentIdentity{Name: explicit, Status: "confirmed"}
	}
	if env := strings.TrimSpace(os.Getenv("SHENDU_AGENT")); env != "" {
		return agentIdentity{Name: env, Status: "confirmed"}
	}

	type brandSignal struct {
		name    string
		session []string
		install []string
	}
	brands := []brandSignal{
		{name: "hermes", session: []string{"HERMES_SESSION_ID"}, install: []string{"HERMES_CONFIG", "HERMES_HOME", "HERMES_PROFILE"}},
		{name: "codex", session: []string{"CODEX_SESSION_ID", "CODEX_THREAD_ID"}, install: []string{"CODEX_HOME"}},
		{name: "claude", session: []string{"CLAUDE_CODE_SESSION_ID"}, install: []string{"CLAUDECODE", "CLAUDE_CONFIG_DIR"}},
		{name: "deepseek-harness", session: []string{"DSH_PROFILE"}, install: []string{"DSH_INSTALL_DIR", "DSH_NODE_EXECUTABLE", "DSH_HOME"}},
		{name: "deepseek", session: []string{"DEEPSEEK_SESSION_ID"}, install: []string{"DEEPSEEK_HOME"}},
		{name: "workbuddy", session: []string{"WORKBUDDY_SESSION_ID"}, install: []string{"WORKBUDDY_HOME"}},
	}
	// A session-scoped variable is set only by the host that spawned this
	// process. An install marker is present in every shell of a machine where
	// that host merely exists, so it must not veto live session evidence.
	for _, keysOf := range []func(brandSignal) []string{
		func(brand brandSignal) []string { return brand.session },
		func(brand brandSignal) []string { return brand.install },
	} {
		detected := []string{}
		for _, brand := range brands {
			for _, key := range keysOf(brand) {
				if strings.TrimSpace(os.Getenv(key)) != "" {
					detected = append(detected, brand.name)
					break
				}
			}
		}
		switch len(detected) {
		case 0:
			continue
		case 1:
			return agentIdentity{Name: detected[0], Status: "inferred"}
		default:
			return agentIdentity{
				Name:   "generic",
				Status: "ambiguous",
				Ambiguities: []string{
					"检测到多个非空 Agent 品牌线索: " + strings.Join(detected, ", ") + "；神都不会按固定优先级静默选择。",
				},
			}
		}
	}
	return agentIdentity{Name: "generic", Status: "unknown"}
}

func resolveAgentName(explicit string) string {
	return resolveAgentIdentity(explicit).Name
}

func splitRunArgs(args []string) ([]string, []string) {
	for index, arg := range args {
		if arg == "--" {
			return args[:index], args[index+1:]
		}
	}
	return args, nil
}

func withEnv(environment []string, overrides map[string]string) []string {
	result := make([]string, 0, len(environment)+len(overrides))
	for _, entry := range environment {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := overrides[key]; !replaced {
			result = append(result, entry)
		}
	}
	for key, value := range overrides {
		result = append(result, key+"="+value)
	}
	return result
}

func appendUnique(values []string, value string) []string {
	if strings.TrimSpace(value) == "" {
		return values
	}
	for _, existing := range values {
		if existing == value {
			return values
		}
	}
	return append(values, value)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func ctx() context.Context {
	return context.Background()
}

type exitCodeError struct {
	code int
	err  error
}

func (e *exitCodeError) Error() string {
	if e.err == nil {
		return fmt.Sprintf("process exited with code %d", e.code)
	}
	return e.err.Error()
}

func (e *exitCodeError) Unwrap() error {
	return e.err
}

func buildInitVerification(report attachReport, doctor doctorReport) initVerification {
	return initVerification{
		ServerReachable:       report.ServerReachable,
		CredentialIssued:      report.ConnectedNow,
		Credentialed:          report.CredentialPath != "",
		Authenticated:         doctor.Authenticated,
		WriteProbeOK:          report.Probe != nil,
		AdapterConfigured:     report.Install != nil && !report.DryRun,
		AdapterTrusted:        hooksTrusted(report.Detection),
		RuntimeObserved:       report.RuntimeObserved,
		RuntimeSessionMatched: report.RuntimeSessionMatched,
		RuntimeReason:         report.RuntimeObservationReason,
		MCP:                   mcpVerificationStages(report),
	}
}

func mcpVerificationStages(report attachReport) map[string]string {
	help := "not_attempted"
	for _, evidence := range report.Detection.Evidence {
		if evidence.Capability == "mcp_config" {
			if evidence.Available {
				help = "config_resolved"
			}
			continue
		}
		if evidence.Capability == "mcp_cli" || evidence.Capability == "native_mcp" {
			if evidence.Available {
				help = "observed"
			} else if evidence.Attempted {
				help = firstNonEmpty(evidence.Reason, "failed")
			} else {
				help = "not_attempted"
			}
		}
	}
	configured := "not_attempted"
	// Every adapter that reports the mcp capability registers the server
	// during install, whether through the host CLI or its config file.
	if !report.DryRun && report.Install != nil && (report.Detection.Adapter == "codex-mcp" || slices.Contains(report.Detection.Capabilities, "mcp")) {
		configured = "configured"
	}
	return map[string]string{
		"help":           help,
		"configured":     configured,
		"initialize":     "unverified",
		"tools_list":     "unverified",
		"tool_call":      "unverified",
		"event_received": boolStage(report.RuntimeObserved, "observed", "unverified"),
	}
}

func boolStage(value bool, whenTrue, whenFalse string) string {
	if value {
		return whenTrue
	}
	return whenFalse
}

func fetchRuntimeObservation(report attachReport) domain.AgentRuntimeObservation {
	cfg, err := loadAgent(report.Detection.AgentName, report.BaseURL)
	if err != nil {
		return domain.AgentRuntimeObservation{Agent: report.Detection.AgentName, Adapter: report.Detection.Adapter, Reason: "credential_error: " + err.Error()}
	}
	timeoutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	observation, err := sdclient.New(cfg.BaseURL, cfg.Token).GetAgentRuntimeObservation(timeoutCtx, report.Detection.AgentName, runtimeEventAdapter(report.Detection.Adapter), currentAgentSessionID(report.Detection.Kind), time.Now().UTC().Add(-10*time.Minute))
	if err != nil {
		return domain.AgentRuntimeObservation{Agent: report.Detection.AgentName, Adapter: report.Detection.Adapter, Reason: "query_error: " + err.Error()}
	}
	return observation
}

func currentAgentSessionID(kind string) string {
	switch adapter.NormalizeKind(kind, "") {
	case "hermes":
		return strings.TrimSpace(os.Getenv("HERMES_SESSION_ID"))
	case "codex":
		return firstNonEmpty(os.Getenv("CODEX_THREAD_ID"), os.Getenv("CODEX_SESSION_ID"))
	case "deepseek":
		return firstNonEmpty(os.Getenv("DSH_SESSION_ID"), os.Getenv("DEEPSEEK_SESSION_ID"))
	case "workbuddy":
		return strings.TrimSpace(os.Getenv("WORKBUDDY_SESSION_ID"))
	default:
		return firstNonEmpty(os.Getenv("DEEPSEEK_SESSION_ID"), os.Getenv("WORKBUDDY_SESSION_ID"))
	}
}
