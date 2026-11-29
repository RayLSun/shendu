# Agent 接入指南

## 1. 接入模型

本地版采用 **CLI-first + 本地 REST**：

```text
Agent Shell
    |
    | shendu <command> --agent <name>
    v
本机 shendu 进程
    |
    | HTTP 127.0.0.1
    v
SQLite + Web 城市
```

这样设计的目的是让只有 Shell/终端能力的 Agent 也能接入，不要求 Agent 原生支持 MCP。

MCP 目前**尚未实现**，属于后续可选增强，不是当前一键接入的前提。

## 2. 前置条件

- macOS、Windows 或 Linux；
- 已获得对应平台的 `shendu` 可执行文件；
- Agent 与神都运行在同一台机器；
- 默认端口 `8787` 未被占用。

从源码构建：

```bash
make build
```

构建产物为 `./bin/shendu`。该命令会先构建 Web UI，再把页面资源嵌入 Go 二进制。

## 3. 一键接入

在 Agent 可调用的 Shell 中运行：

```bash
./bin/shendu connect --agent codex --kind codex
```

`connect` 会完成以下动作：

1. 检查目标地址（默认 `http://127.0.0.1:8787`）；
2. 如果本地服务未启动，按目标地址的 loopback 主机和端口启动当前二进制的 `serve` 子命令；
3. 首次运行时自动创建权限为 `0700` 的配置目录和日志文件；
4. 向仅允许 loopback 的本机接口申请 Agent Token；
5. 把 Token 和工作区地址保存到本机配置目录；
6. 输出一段可直接粘贴给 Agent 的神都施工提示词，并使用当前二进制的绝对路径。

常见 Agent 名称：

```bash
./bin/shendu connect --agent hermes --kind hermes
./bin/shendu connect --agent deepseek --kind deepseek-harness
./bin/shendu connect --agent workbuddy --kind workbuddy
./bin/shendu connect --agent generic --kind shell
```

如果服务由用户自己管理：

```bash
./bin/shendu serve
./bin/shendu connect --agent codex --kind codex --no-start
```

## 4. 凭证位置与权限

凭证目录权限为 `0700`，凭证文件权限为 `0600`。

典型路径：

| 系统 | 路径 |
|---|---|
| macOS | `~/Library/Application Support/shendu/agents/<agent>.json` |
| Windows | `%AppData%\shendu\agents\<agent>.json` |
| Linux | `~/.config/shendu/agents/<agent>.json` |

数据库默认位于同一配置目录：

```text
<配置目录>/shendu.db
```

自动启动日志：

```text
<配置目录>/shendu.log
```

可以通过环境变量覆盖：

```bash
export SHENDU_CONFIG_DIR=/custom/config
export SHENDU_DB=/custom/data/shendu.db
export SHENDU_URL=http://127.0.0.1:8799
export SHENDU_TOKEN=sd_xxx
```

服务地址优先级为 `--url > SHENDU_URL > Agent 凭证中的 base_url`。设置 `SHENDU_TOKEN` 后会跳过凭证文件，并结合 `SHENDU_URL` 直接请求服务。

不要把 Token 粘贴到 Agent 提示词、代码仓库或长期保留的 shell 历史中。正常使用时由 CLI 自动读取凭证文件。

## 5. Agent 常用命令

```bash
# 查看未完工大楼
shendu task list --agent codex

# 创建任务
shendu task create --title "项目名称" \
  --summary "项目简述" \
  --district technology \
  --scale standard \
  --subtasks "需求,实现,验收" \
  --agent codex

# 读取完整任务上下文和最新交接
shendu task context <task-id> --agent codex

# 领取写租约；默认 30 分钟
shendu task claim <task-id> --agent codex

# 续租
shendu heartbeat <task-id> --agent codex

# 写检查点
shendu checkpoint <task-id> --agent codex \
  --summary "已完成数据模型" \
  --next "继续实现 API" \
  --progress 40

# 提交交接并释放租约
shendu handoff <task-id> --agent codex \
  --goal "完成本地版" \
  --status "任务内核已可用" \
  --completed "SQLite,CLI" \
  --next "补充 MCP" \
  --files "/path/to/file.go"

# 不带交接直接释放
shendu task release <task-id> --agent codex

# 完成任务
shendu task complete <task-id> --agent codex
```

所有子命令的位置参数可以放在选项前或后，例如以下两种写法等价：

```bash
shendu task context --agent codex <task-id>
shendu task context <task-id> --agent codex
```

## 6. 推荐给 Agent 的工作约束

- 开始前必须读取 `task context`；
- 不要只依据当前聊天记录继续工作；
- 开始写入前先 `claim`；
- 每个明确阶段结束后立即 `checkpoint`；
- 长任务定期 `heartbeat`；
- 正常结束必须写 `handoff`；
- 失败尝试、风险和未完成项必须明确记录；
- 绝不伪造未实际完成的工作；
- 不把 API Key、密码、Cookie、私钥写入任务或交接。

## 7. REST 接入

本地 REST 基础地址：

```text
http://127.0.0.1:8787/api/v1
```

已实现路由：

```text
GET  /healthz
GET  /api/v1/tasks
POST /api/v1/tasks
GET  /api/v1/tasks/{task_id}
GET  /api/v1/tasks/{task_id}/context
POST /api/v1/tasks/{task_id}/claim
POST /api/v1/tasks/{task_id}/heartbeat
POST /api/v1/tasks/{task_id}/checkpoints
POST /api/v1/tasks/{task_id}/handoffs
POST /api/v1/tasks/{task_id}/release
POST /api/v1/tasks/{task_id}/complete
GET  /api/v1/city
GET  /api/v1/workspace
GET  /api/v1/workspace/export
POST /api/v1/workspace/import
POST /api/v1/agents/connect
GET  /api/v1/agents/me
```

Agent 写操作使用：

```http
Authorization: Bearer <token>
Idempotency-Key: <stable-request-id>
Content-Type: application/json
```

所有接口只通过 loopback 暴露。`agents/connect` 还额外校验请求来源必须是 loopback。

## 8. 当前限制

- 没有 MCP Server；
- 没有 OpenAPI 描述文件；
- 没有 Decision/Artifact 写接口；
- 没有 Subtask 更新接口；
- 没有附件文件上传，只能保存外部 URI；
- 没有自动备份；
- Web 使用 10 秒轮询，不是实时推送；
- 本地 Owner 读接口和导入接口依赖“本机可信”安全模型。
