# 神都首次接入与 DSH 全量问题修复实施计划

> **执行约束:** 本任务由单一 worker 顺序执行；不启动子代理，不 commit/push/PR/release，不修改真实宿主配置、数据库或现有服务。每一步先写失败测试并确认 RED，再做最小 GREEN，最后重构并重跑。

**Goal:** 修复首次接入、DSH 身份/能力诊断、初始化验收、服务发现与运维、dry-run 副作用、发布 bootstrap、Web/API/OpenAPI 文档和任务完成事务中的全部已确认问题，并以隔离验证证明边界。

**Architecture:** 保留现有 `init`/`skill` dirty 工作树实现和兼容字段，在其上增加向后兼容的证据模型、身份与 runtime 分离、运行时观测验收、服务身份握手和受控 service 命令。已知宿主只执行已验证配置安装；未知宿主只给 shell-safe 绝对路径和明确 next action。

**Tech Stack:** Go 1.24、SQLite、React 19、Vite、TypeScript、GitHub Actions、POSIX/PowerShell bootstrap scripts。

**Baseline:** 原始 dirty worktree 的 HEAD 为 `979311d5c962c3cd9332fe65659f5b22628ccbb3`，评审时为 27 modified + 7 untracked。文件级 SHA-256 manifest、tracked diff 和源码快照仅保存在仓库外的本机验证 artifact 中，不纳入仓库提交。

---

## 发现覆盖矩阵

| 发现 | 修复阶段 | 主要验证 |
|---|---|---|
| C-01 clean HEAD 缺统一入口 | 5、6 | 干净打包首命令 smoke、CLI help/README/Wiki 一致 |
| C-02 Codex 运行时被 App bundle 静默替换 | 1 | 旧 PATH + 新 App 返回 ambiguity，不自动装 A |
| H-01 manual MCP 无真实下一步 | 2 | 旧 Codex 输出绝对 executable、注册/握手/调用阶段 |
| H-02 Hermes 重复 init 误 ready | 2 | 无新鲜 runtime event 时保持 restart/verification required |
| H-03 任意 200 当神都 | 3 | 错误服务、legacy、旧版本、端口冲突分别诊断 |
| H-04 dry-run 触发宿主探测副作用 | 4 | 配置/token/DB/宿主快照前后一致 |
| H-05 空 env/多品牌/显式 generic 误判 | 1、2 | 空值忽略、冲突 ambiguity、显式值优先非能力证明 |
| H-06 Hermes 仅凭名字/文件升 A | 1 | 版本成功 + hooks 管理 help 契约才允许 A |
| H-07 bootstrap/发布路径不完整 | 5、6 | 跨平台打包、checksum、clean-home 首命令 smoke |
| H-08 三套入口/状态叙述 | 5、Wiki | `init` 唯一用户入口，`attach` 兼容/底层 |
| M-01 Web 无条件展示 Codex skill | 5 | 按 agent/平台结果给命令，不假定 Codex |
| M-02 无 service status/start/stop/restart | 3 | PID/version ownership 校验，只管理自己的实例 |
| M-03 新 Agent 矩阵缺测试 | 全程 | 表格中的失败场景均有真实行为测试 |
| M-04 CompleteTask 错滚/错传播 | 7 | 注入更新失败，task/lease/execution 全部回滚 |
| DSH BUG-1 空值品牌误判 | 1 | 空 `HERMES_*`/`CODEX_*` 不提供品牌证据 |
| DSH BUG-2 generic 状态覆盖 B | 2 | identity 与 delivery mode 分开，generic B 仍给 wrapper |
| DSH BUG-3 ready 未绑运行时 | 2 | 只有 adapter+agent+session+新鲜度匹配事件才 runtime_verified |
| DSH BUG-4 未尝试写成不支持 | 1 | attempted/stage/reason/candidate_source 结构化区分 |
| DSH BUG-5 manual MCP 无下一步 | 2 | Codex 已知格式自动注册；未知宿主安全命令 |
| DSH BUG-6 任意 200 视为神都 | 3 | service/version/local_only 握手 |
| DSH BUG-7 dry-run 宿主副作用 | 4 | dry-run 不运行 app-server 探测，明确 deferred verification |

## Phase 0：基线与安全边界

**Files:**
- Snapshot: 仓库外本机验证 artifact（不提交）
- Report: `docs/superpowers/reports/2026-12-01-shendu-onboarding-remediation-report.md`

**Steps:**
1. 对每个 tracked 文件及 7 个 untracked 文件记录 mode/size/SHA-256。
2. 复制当前 dirty tracked 增量和 untracked 源码到隔离 worktree，并逐文件 `cmp`。
3. 实施期间所有动态实验使用 `t.TempDir()` 或临时 `HOME`/`XDG_*`/`CODEX_HOME`/`HERMES_*`/`DSH_*`、临时 SQLite 和 loopback 随机端口。
4. 最终只把相对快照的增量应用回原项目；应用前逐文件比对原项目仍等于基线，否则报告冲突且不覆盖。

## Phase 1：Evidence、身份、runtime 与 DSH 候选

**Files:**
- Modify: `internal/adapter/capability.go`
- Modify: `internal/adapter/capability_test.go`
- Modify: `internal/cli/agent.go`
- Modify: `internal/cli/cli_test.go`

**RED tests:**
- `TestResolveAgentIdentityIgnoresEmptyBrandEnvironment`
- `TestResolveAgentIdentityReportsMultipleBrands`
- `TestResolveAgentIdentityExplicitWinsButDoesNotProveCapability`
- `TestDetectCodexKeepsPATHRuntimeWhenNewAppBundleAlsoExists`
- `TestDetectExplicitCodexExecutableCanUseVerifiedRuntime`
- `TestDSHCandidatesUseInstallDirButNotNodeExecutable`
- `TestGenericWithoutExecutableReportsNotAttemptedCandidateAbsent`
- `TestGenericWithExecutableStillProbesMCPHelp`
- `TestEvidenceDistinguishesExecutionFailureAndUnsupportedHelp`
- `TestCapabilityProbeHonorsOverallTimeout`

**GREEN changes:**
1. 扩展 `Evidence`，新增 `Attempted`、`Stage`、`Reason`、`CandidateSource`，保留 `Available/Source/Detail`。
2. 扩展 `Detection`，新增 `IdentityStatus`、`RuntimeExecutable`、`RuntimeSource`、`Ambiguities`、`TransportModes`、`Verification`，保留 `Level/Adapter/Capabilities`。
3. 新增 `DetectionOptions`/`DetectWithOptions`；`Detect` 保留兼容 wrapper。
4. 新增 `resolveAgentIdentity`，只读取非空环境值；`SHENDU_AGENT`/`--agent` 最高优先；多品牌返回 ambiguity；DSH 仅由 `DSH_INSTALL_DIR`/`DSH_NODE_EXECUTABLE` 等线索进入未知 runtime 候选，不把 Node 当 CLI。
5. 显式 `--executable` 加入 `attach/init/doctor`；值优先但只有探测成功才成为能力证明。
6. Codex PATH 候选与 App bundle 候选分开；出现多候选且当前不确定时给出 `ambiguous_runtime`，不静默替换、不安装 A。
7. DSH 从显式 executable、`DSH_INSTALL_DIR` 下的已知 launcher 形状和本机 bundle 只做候选发现；仅对实际存在且可执行的 launcher 跑 `--version`/`mcp --help`，失败分类为 execution_failed/unsupported_help。
8. generic path 为空时不执行空 executable；有路径时仍执行 MCP help，允许 C。
9. Hermes 只有在 executable 的 `--version` 成功且 `hermes hooks --help` 成功并显示 hook 管理契约时才允许 A；环境变量或仅文件存在只作候选。
10. 所有能力探测共享总 deadline；每个失败保留 stderr 摘要和可行动 next action。

## Phase 2：初始化状态、凭证、MCP 安装与运行时验收

**Files:**
- Modify: `internal/cli/agent.go`
- Modify: `internal/cli/attach_e2e_test.go`
- Modify: `internal/cli/cli_test.go`
- Modify: `internal/adapter/codex.go`
- Modify: `pkg/client/client.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/server_test.go`
- Modify: `internal/store/agent_events.go`
- Modify: `internal/store/agent_events_test.go`

**RED tests:**
- `TestInitHermesDoesNotBecomeReadyBeforeFreshRuntimeEvent`
- `TestInitCodexDoesNotBecomeReadyFromAttachProbe`
- `TestRuntimeObservationRequiresMatchingAdapterAgentSessionAndFreshness`
- `TestInitExplicitCodexInstallsMCPOnlyAfterProbe`
- `TestInitDryRunNeverInstallsMCP`
- `TestExplicitGenericPreservesWrapperNextAction`
- `TestManualMCPReportHasAbsoluteExecutableAndVerificationStages`

**GREEN changes:**
1. `initReport` 新增兼容 `Verification`：`server_reachable`、`credential_issued`、`credentialed`、`authenticated`、`write_probe_ok`、`adapter_configured`、`adapter_trusted`、`runtime_observed`、`mcp_configured`、`mcp_handshake_ok`、`tool_invoked`。
2. `ready` 只有在对应 adapter 的 runtime observation 为 `observed=true` 时才返回；安装仍需重启/信任时分别返回 `restart_required`/`trust_required`，否则 `verification_required`。
3. 增加 loopback-only runtime observation API：按 agent、adapter、最近时间查询匹配的 AgentEvent；禁止以 attach-probe、其他 agent 或陈旧 session 解锁。
4. `init` 完成后查询 runtime observation；事件不存在时给“新会话内运行一次真实任务后重跑 init/doctor”的 next action，不循环重复 init。
5. 已知 Codex 且 `MCPCLI=true` 时，非 dry-run 调用现有 `InstallCodexMCP`；dry-run 仅输出计划。MCP 注册、initialize、tools/list、tools/call 分别报告状态。
6. 未知 MCP 宿主只输出 shell-safe 绝对 executable 注册命令；不写未知格式。
7. 保留当前 loopback 单用户凭证模型；身份未知时若已签发凭证，明确 `credential_issued=true` 与 `ready=false`，不扩大认证系统。

## Phase 3：服务身份握手、启动与运维

**Files:**
- Modify: `internal/cli/cli.go`
- Modify: `internal/cli/cli_test.go`
- Modify: `internal/cli/attach_e2e_test.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/server_test.go`
- Modify: `openapi.yaml`
- Modify: `internal/api/openapi.yaml`
- Modify: `README.md`
- Modify: `docs/agent-onboarding.md`

**RED tests:**
- `TestEnsureServerRejectsWrongServiceWith200`
- `TestEnsureServerDistinguishesLegacyAndIncompatibleVersion`
- `TestEnsureServerDistinguishesPortConflictAndBindFailure`
- `TestRunServeOnlyPrintsStartedAfterSuccessfulBind`
- `TestServiceStatusReportsIdentityAndVersion`
- `TestServiceStopRefusesUnownedPID`
- `TestServiceRestartOnlyManagesOwnedInstance`

**GREEN changes:**
1. 用结构化 `healthStatus` 读取 `/healthz` 的 `service`、`version`、`local_only`、`protocol_version`；错误服务、legacy、缺少字段、不兼容版本、不可达分别诊断。
2. `ensureServer` 只在 listener bearer/bind 成功后返回，并记录 `service.json`：PID、port、version、started_at、executable、workspace/db identity。
3. 增加 `shendu service status|start|stop|restart`。stop/restart 前校验 PID 存活、process executable 或 service identity、version/ownership；无法证明拥有权时拒绝 kill。
4. 端口冲突不 kill 任意进程；输出占用端口、错误服务身份/版本和迁移建议。
5. 测试全部使用随机 loopback 端口和临时 PID/status 文件。

## Phase 4：dry-run 与宿主副作用

**Files:**
- Modify: `internal/cli/agent.go`
- Modify: `internal/adapter/capability.go`
- Modify: `internal/cli/attach_e2e_test.go`
- Modify: `internal/cli/cli_test.go`

**RED tests:**
- `TestAttachDryRunSkipsAppServerTrustProbeAndReportsDeferred`
- `TestDryRunPreservesHostConfigsAndShenduState`
- `TestNonDryRunStillRunsSafeCapabilityProbes`

**GREEN changes:**
1. dry-run 只运行只读版本/help 探测；跳过 `codex app-server` 等可能写宿主日志/state 的信任探测，返回 `deferred_verification`。
2. 对 `SHENDU_CONFIG_DIR`、agent config、SQLite、Hermes/Codex 配置做前后内容/模式哈希快照测试。
3. 报告明确区分“神都未写”与“宿主未侧写”；无法只读证明的部分不宣称零副作用。

## Phase 5：CLI/API/OpenAPI/Web/仓库文档

**Files:**
- Modify: `internal/cli/cli.go`
- Modify: `internal/adapter/capability.go`
- Modify: `internal/api/server.go`
- Modify: `internal/api/server_test.go`
- Modify: `openapi.yaml`
- Modify: `internal/api/openapi.yaml`
- Modify: `web/src/components/OnboardingModal.tsx`
- Modify: `web/src/lib/api.ts`
- Modify: `web/src/types.ts`
- Modify: `web/src/App.tsx`
- Modify: `README.md`
- Modify: `docs/agent-onboarding.md`
- Modify: `docs/architecture.md`
- Create: `AGENTS.md`
- Create: `docs/superpowers/specs/2026-12-01-shendu-onboarding-remediation-design.md`

**GREEN changes:**
1. 唯一用户入口写为 `shendu init --auto`；`attach --auto` 只作内部/兼容入口，旧脚本仍工作。
2. A/B/C 保留旧字段，新增 `transport_modes`/显示语义 `hooks|wrapper|manual`；MCP 可与 hooks 并存；wrapper 只承诺 process 级 turn。
3. Web onboarding 只默认展示 `init --auto`；技能命令按当前 detection/agent 或显式不可复制示例条件显示，不再无条件给 Hermes/DSH 安装 Codex skill。
4. OpenAPI 双份同步 health、runtime observation、onboarding 字段；增加一致性测试/验证命令。
5. 新增短 AGENTS bootstrap：先 `init --auto --json`，按状态处理；不覆盖已有指令。
6. 文档明确代码已修/待真实宿主验收/待发布三类状态。

## Phase 6：bootstrap、打包与 CI

**Files:**
- Modify: `Makefile`
- Modify: `.github/workflows/ci.yml`
- Create: `.github/workflows/release.yml`
- Create: `scripts/build-release.sh`
- Create: `scripts/build-release.ps1`
- Create: `scripts/install.sh`
- Create: `scripts/install.ps1`
- Create: `scripts/smoke-clean-home.sh`
- Create: `scripts/smoke-clean-home.ps1`
- Modify: `README.md`
- Modify: `docs/agent-onboarding.md`

**GREEN changes:**
1. 打包流程先构建 Web，再构建 macOS/Linux/Windows 二进制，包含 Web 资源，输出 `checksums.txt` 和版本清单。
2. 安装脚本按平台/架构选择包、验证 checksum、安装到可配置目录；失败给出明确依赖/路径错误。
3. CI 增加干净 HOME 首命令 smoke：解包后执行 `shendu version`、`shendu help`、`init --help`，并验证 Web 资源存在。
4. release workflow 仅手动/标签触发配置，本次不触发、不发布；文档不得宣称已有公开 release。
5. 跨平台本地无法实机验证的部分标记 build-only，并保留 Windows/macOS runner 验证入口。

## Phase 7：CompleteTask 事务一致性

**Files:**
- Modify: `internal/store/tasks.go`
- Modify: `internal/store/store_test.go`

**RED tests:**
- `TestCompleteTaskRollsBackWhenLeaseUpdateFails`
- `TestCompleteTaskRollsBackWhenExecutionUpdateFails`
- `TestCompleteTaskPropagatesRowsAffectedError`
- `TestCompleteTaskRollsBackWhenTaskUpdateMisses`

**GREEN changes:**
1. 检查 lease/execution update 的 `ExecContext` 错误，失败立即返回并 rollback。
2. 检查 task update `RowsAffected` 错误；0 行返回 `ErrNotFound`。
3. 用 SQLite trigger/临时 schema 注入失败，断言 task 状态、lease 状态、execution 状态和 completed event 均未提交。
4. 重构辅助更新函数，避免 happy-path 重复但不扩大范围。

## Phase 8：验证矩阵与交付报告

**Commands (record exit code/output):**
```bash
gofmt -w $(find . -name '*.go' -not -path './web/*')
make build
go test ./... -count=1
go test -race ./... -count=1
go vet ./...
cd web && pnpm build
cmp openapi.yaml internal/api/openapi.yaml
git diff --check
```

**Isolated onboarding matrix:**
- 旧 PATH Codex + 新 App
- explicit runtime
- 空/冲突 brand env
- DSH bundle-only/no CLI
- generic valid MCP/help failure
- 未授权 Hermes 重复 init
- 错误服务 200/legacy/旧版本/bind 冲突
- clean HOME
- dry-run 无神都及宿主配置写入
- C 级准确 next action
- wrapper 语义
- Web 不同 agent 安装引导

**Report:** 写 `docs/superpowers/reports/2026-12-01-shendu-onboarding-remediation-report.md`，记录相对 dirty 基线的文件清单、每个发现状态、实际命令/退出码、未验证项、原项目集成状态与逐文件回滚方法。

## Phase 9：Wiki 同步

**Files:**
- Modify: Obsidian `神都/03-Agent接入协议.md`
- Modify: Obsidian `神都/07-决策记录.md`
- Modify: Obsidian `神都/12-Hermes-Hook修复方案与审核记录.md`
- Modify: Obsidian `神都/20261201-神都首次接入评审与DSH补充调查.md`

**Rules:**
1. 原评审笔记保留为历史证据，只追加修复进展，不抹去原发现。
2. 03/07 更新统一入口、身份/runtime 分离、verification 状态与能力矩阵。
3. 12 追加本次 Hermes 版本/契约验证和无证据时不承诺 A 的边界，保留历史事实。
4. 明确标注“代码已修”“待真实宿主验收”“待发布”，不把未执行 DSH 端到端写成已通过。
5. 不自动 git sync。

## Phase 10：安全增量回灌原项目

**Steps:**
1. 从隔离 worktree生成相对基线的文件级 patch 清单，排除本机验证 artifact 和生成物。
2. 对每个 tracked 修改文件，重新计算原项目当前 SHA-256；不等于基线则记录冲突并跳过。
3. 新文件必须不存在才写入；不删除任何用户未跟踪文件。
4. 应用后在原项目重跑 `make build`、Go tests/race/vet、Web build、OpenAPI cmp、`git diff --check`。
5. 生成回滚清单：修改文件可从本机基线快照恢复，新增文件按清单删除；不执行 `checkout/reset/stash`。
