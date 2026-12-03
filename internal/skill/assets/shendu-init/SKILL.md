---
name: shendu-init
description: Initialize Shendu for the current agent. Use when the user asks to install, connect, initialize, diagnose, or verify Shendu for an agent session.
---

<!-- managed-by: shendu -->

# 神都初始化技能

你正在为当前 Agent 初始化神都。神都是本地持久任务城邦；本技能只负责按状态机编排初始化，不读取或上传完整会话正文。

## 第一步：运行初始化

在**当前 Agent 自己的 Shell 工具**中运行：

```bash
{{SHENDU_EXECUTABLE}} init --auto --json
```

不要预设 Agent 名称或类型。必须使用 `init` 返回的 `detection.agent_name`、`detection.kind`、`detection.identity_status`、`detection.transport_modes`、`detection.level` 和 `verification`。多 runtime 候选时不要自行挑一个；可请用户确认当前 executable 后使用 `--executable /absolute/path`。

## 第二步：按状态继续

### `ready`

初始化报告为 ready。再运行：

```bash
{{SHENDU_EXECUTABLE}} doctor --json
```

确认 `server_reachable`、`credential_found`、`authenticated`、`verification.write_probe_ok` 和 `verification.runtime_observed` 均为 `true` 后，向用户报告完成。仅有配置文件或 doctor 认证不代表 hooks 已在运行时执行。

### `restart_required`

配置已经安装，但当前会话不会热加载 hooks 或 MCP。告诉用户必须新建 Agent 会话，再在新会话中运行：

```bash
{{SHENDU_EXECUTABLE}} doctor --json
```

不要声称当前会话已经完成运行时验证。

### `verification_required`

配置或信任已经存在，但没有匹配当前 `agent + adapter` 的新鲜生命周期事件。让用户新建 Agent 会话并完成一次真实任务；收到事件后再运行一次 `init --json`。不要为了刷新状态反复 init，也不要把 attach-probe 当作 hooks 事件。

### `trust_required`

神都 hooks 已安装，但尚未全部 trusted。让用户在 Agent 宿主中审查并批准神都 hooks。不要手工伪造 trusted 状态。

### `identity_required`

只识别到 `generic` Shell，无法安全判断当前 Agent。停止自动安装，向用户报告：

- `detection.agent_name`
- `detection.kind`
- `detection.level`
- 缺失的可执行文件或 MCP 入口

然后请用户提供真实的 Agent 启动命令，或配置神都 MCP。不要猜测 Agent 名称或类型。

### `manual_mcp_required`

当前 Agent 提供 MCP 接口，但神都不能安全修改未知配置。向用户展示初始化报告中的 shell-safe 绝对路径注册命令，并按 `verification.mcp` 分别解释 help、配置安装、initialize、tools/list、tools/call 和事件到达；未验证阶段不能写成成功。

### `wrapped_process_required`

当前 Agent 只能使用 B 级进程包装。向用户展示初始化报告中的 `shendu run` 命令，并说明必须由 `shendu run` 作为父进程重新启动会话。

## 按宿主完成 MCP 接入

MCP 让当前 Agent 拥有 `task_context`、`task_checkpoint`、`task_handoff` 等工具，是日常语义推送的通道。初始化通过后按宿主处理：

- **Codex**：`init` 在 `codex mcp --help` 验证通过时会自动注册；未注册时执行报告中的 `codex mcp add shendu -- {{SHENDU_EXECUTABLE}} mcp --agent <agent>`。
- **Hermes**：在 Hermes `config.yaml` 的 `mcp_servers` 下添加 stdio server `shendu`，命令为 `{{SHENDU_EXECUTABLE}} mcp --agent <agent>`。修改前备份文件，保留用户已有字段。
- **DSH Desktop（Electron）**：其配置由应用独占管理，命令行无法读写，不要尝试修改其 profile 或用 `dsh --patch` 绕过。向用户给出精确操作：打开 DSH Desktop 的 MCP 设置，新增 server，命令填 `{{SHENDU_EXECUTABLE}}` 的绝对路径，参数填 `mcp --agent deepseek-harness`，保存后重启 DSH Desktop。用户的口头确认不算完成，继续下一步验证。
- **其他宿主**：只展示 shell-safe 注册命令，不修改未知配置。

## 验证 MCP 握手（必须）

在 Agent 会话中运行 `{{SHENDU_EXECUTABLE}} doctor --agent <agent> --json`：

- `mcp_initialized_at` 非空：宿主确实拉起了 `shendu mcp` 并完成握手，MCP 接入完成。
- 为空：宿主尚未拉起 MCP。请用户新建会话或重启宿主后再次运行 `doctor`；不要声称 MCP 已可用。

不要为了"测试"而手动运行 `shendu mcp`：那也会产生握手标记，让验证失真。

## 安装常驻指令（日常自动推送的保证）

hooks 负责 session / turn 生命周期事件的自动上报；检查点、决策和交接需要 Agent 主动调用工具，这依赖宿主的常驻指令。把下面片段提供给用户，并协助加入宿主的常驻指令（Codex：仓库 `AGENTS.md`；Hermes：`SOUL.md`；DSH：其系统提示或记忆设置）：

```text
任务跟踪通过 shendu MCP 工具进行：
- 开始任务前先 task_context 读取最新交接；需要写入时 task_claim 领取租约。
- 阶段性进展写 task_checkpoint；关键选择写 decision_record。
- 结束会话前必须 task_handoff：已完成、未完成、失败尝试、风险、下一步。
```

## 安全边界

- 不修改未知 Agent 配置。
- 不自动信任 hooks。
- 不猜测 Agent 名称或类型。
- 不把 Token、密钥或完整私有思维链写入神都。
- `--dry-run` 不写神都配置、不申请凭证、不发送真实业务事件，并跳过可能写宿主日志/state 的 trust 探测；未执行项标为 deferred。
