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

不要预设 Agent 名称或类型。必须使用 `init` 返回的 `detection.agent_name`、`detection.kind` 和 `detection.level`。

## 第二步：按状态继续

### `ready`

初始化完成。再运行：

```bash
{{SHENDU_EXECUTABLE}} doctor --json
```

确认 `server_reachable`、`credential_found` 和 `authenticated` 均为 `true` 后，向用户报告完成。

### `restart_required`

配置已经安装，但当前会话不会热加载 hooks 或 MCP。告诉用户必须新建 Agent 会话，再在新会话中运行：

```bash
{{SHENDU_EXECUTABLE}} doctor --json
```

不要声称当前会话已经完成运行时验证。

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

当前 Agent 提供 MCP 接口，但神都不能安全修改未知配置。向用户展示初始化报告中的 MCP 注册命令，并说明注册后必须新建会话。

### `wrapped_process_required`

当前 Agent 只能使用 B 级进程包装。向用户展示初始化报告中的 `shendu run` 命令，并说明必须由 `shendu run` 作为父进程重新启动会话。

## 安全边界

- 不修改未知 Agent 配置。
- 不自动信任 hooks。
- 不猜测 Agent 名称或类型。
- 不把 Token、密钥或完整私有思维链写入神都。
- `--dry-run` 不写配置、不申请凭证、不发送真实业务事件。
