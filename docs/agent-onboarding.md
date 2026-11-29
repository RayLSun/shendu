# Agent 接入指南

## 1. 接入模型

本地版同时提供三条接入路径：

```text
Agent Shell ──> shendu CLI ──┐
MCP Client ──> stdio MCP ───┼──> 127.0.0.1:8787 ──> SQLite + 本机文件
自定义 Agent ──> REST/SDK ───┘
```

- **CLI-first**：只有 Shell 能力的 Agent 也能接入；
- **stdio MCP**：原生支持 MCP 的 Agent 可直接使用 13 个工具；
- **REST/OpenAPI/Go SDK**：供自定义 Agent 使用。

MCP 不会自动捕获会话。Agent 仍必须主动调用工具写入任务状态和交接包。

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

在目标 Agent 可调用的 Shell 中运行：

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
./bin/shendu connect --agent codex --kind codex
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

## 4. stdio MCP 配置

先完成对应 Agent 的 `connect`，再把绝对二进制路径和 Agent 名写入 MCP 客户端配置。

通用结构：

```json
{
  "mcpServers": {
    "shendu": {
      "command": "/absolute/path/to/shendu",
      "args": ["mcp", "--agent", "codex"]
    }
  }
}
```

Windows 使用 `shendu.exe` 的绝对路径，例如：

```json
{
  "mcpServers": {
    "shendu": {
      "command": "C:\\Tools\\shendu\\shendu.exe",
      "args": ["mcp", "--agent", "codex"]
    }
  }
}
```

不同 MCP 客户端的配置文件位置和字段名可能不同，但核心就是启动：

```text
<shendu 绝对路径> mcp --agent <已 connect 的 Agent 名>
```

### Codex 注册示例

```bash
codex mcp add shendu -- /absolute/path/to/shendu mcp --agent codex
codex mcp list
```

注册成功后，Codex 的新会话会获得 13 个 `task_*` / `subtask_*` / `decision_*` 等工具。正在运行的旧会话不会热加载新 MCP Server，需要新建会话。

MCP 只提供工具，不等于自动记录。Agent 仍必须被提示词、项目 `AGENTS.md` 或宿主 hooks 明确要求调用 `task_context`、`task_claim`、`task_checkpoint` 和 `task_handoff`。神都不会读取或抓取 Codex 的聊天记录。

## 5. MCP 工具

当前提供 13 个工具：

| 工具 | 作用 |
|---|---|
| `task_list` | 列出任务大楼 |
| `task_context` | 读取任务、楼层、决策、产物、执行、交接和租约上下文 |
| `task_create` | 创建任务，可带初始楼层和依赖 |
| `task_claim` | 领取任务施工权 |
| `task_checkpoint` | 主动写入进度检查点 |
| `task_handoff` | 创建交接包并可释放租约 |
| `task_complete` | 标记任务竣工 |
| `subtask_create` | 新建楼层 |
| `subtask_update` | 更新楼层标题、说明、状态和顺序 |
| `decision_record` | 记录关键决策与理由 |
| `artifact_register` | 登记外部 URI 产物 |
| `transcript_import` | 显式导入 JSON/JSONL 会话转录 |
| `attachment_upload` | 上传 Base64 编码的附件 |

Heartbeat、事件订阅和备份恢复通过 CLI 或 REST 使用。

## 6. 凭证位置与权限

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

附件、转录和备份：

```text
<配置目录>/attachments/
<配置目录>/transcripts/
<配置目录>/backups/
```

可以通过环境变量覆盖：

```bash
export SHENDU_CONFIG_DIR=/custom/config
export SHENDU_DB=/custom/data/shendu.db
export SHENDU_URL=http://127.0.0.1:8799
export SHENDU_TOKEN=sd_xxx
```

服务地址优先级为 `--url > SHENDU_URL > Agent 凭证中的 base_url`。设置 `SHENDU_TOKEN` 后会跳过凭证文件，并结合 `SHENDU_URL` 直接请求服务。

不要把 Token 粘贴到 Agent 提示词、代码仓库或长期保留的 shell 历史中。正常使用时由 CLI 或 MCP 进程自动读取凭证文件。

## 7. Agent 常用命令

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

# 楼层、决策与产物
shendu subtask add <task-id> --agent codex --title "验收"
shendu subtask update <task-id> <subtask-id> --agent codex --status done
shendu decision add <task-id> --agent codex \
  --title "采用 SQLite" \
  --decision "本地版使用 SQLite" \
  --rationale "单文件、零服务依赖"
shendu artifact add <task-id> --agent codex \
  --kind file --title "设计文档" --uri "/path/to/design.md"

# 附件和转录
shendu attachment add <task-id> --agent codex --file ./report.pdf --title "验收报告"
shendu transcript import <task-id> --agent codex --file ./session.jsonl --source codex

# 提交交接并释放租约
shendu handoff <task-id> --agent codex \
  --goal "完成本地版" \
  --status "任务内核已可用" \
  --completed "SQLite,CLI,MCP" \
  --next "执行验收" \
  --files "/path/to/file.go"

# 不带交接直接释放
shendu task release <task-id> --agent codex

# handoff/release 已释放租约；完成任务前需要再次 claim
shendu task claim <task-id> --agent codex
shendu task complete <task-id> --agent codex
```

所有子命令的位置参数可以放在选项前或后，例如以下两种写法等价：

```bash
shendu task context --agent codex <task-id>
shendu task context <task-id> --agent codex
```

## 8. 推荐给 Agent 的工作约束

- 开始前必须读取 `task context`；
- 不要只依据当前聊天记录继续工作；
- 开始写入前先 `claim`；
- 每个明确阶段结束后立即 `checkpoint`；
- 长任务定期 `heartbeat`；
- 正常结束必须写 `handoff`；
- 失败尝试、风险和未完成项必须明确记录；
- 绝不伪造未实际完成的工作；
- 不把 API Key、密码、Cookie、私钥写入任务或交接。

## 9. REST 接入

本地 REST 基础地址：

```text
http://127.0.0.1:8787/api/v1
```

完整协议：

```text
http://127.0.0.1:8787/openapi.yaml
```

主要路由：

```text
GET   /healthz
GET   /openapi.yaml
GET   /api/v1/tasks
POST  /api/v1/tasks
GET   /api/v1/tasks/{task_id}
GET   /api/v1/tasks/{task_id}/context
GET   /api/v1/tasks/{task_id}/subtasks
POST  /api/v1/tasks/{task_id}/subtasks
PATCH /api/v1/tasks/{task_id}/subtasks/{subtask_id}
POST  /api/v1/tasks/{task_id}/decisions
POST  /api/v1/tasks/{task_id}/artifacts
POST  /api/v1/tasks/{task_id}/transcripts/import
POST  /api/v1/tasks/{task_id}/attachments
POST  /api/v1/tasks/{task_id}/claim
POST  /api/v1/tasks/{task_id}/heartbeat
POST  /api/v1/tasks/{task_id}/checkpoints
POST  /api/v1/tasks/{task_id}/handoffs
POST  /api/v1/tasks/{task_id}/release
POST  /api/v1/tasks/{task_id}/complete
GET   /api/v1/artifacts/{artifact_id}/download
GET   /api/v1/events/stream
GET   /api/v1/city
GET   /api/v1/workspace
GET   /api/v1/workspace/export
POST  /api/v1/workspace/import
POST  /api/v1/agents/connect
GET   /api/v1/agents/me
```

Agent 写操作使用：

```http
Authorization: Bearer <token>
Idempotency-Key: <stable-request-id>
Content-Type: application/json
```

附件和转录限制：

- 单个附件最大 32 MiB；
- 单次转录最大 16 MiB；
- 转录支持 JSON 和 JSONL；
- 不自动抓取任何 Agent 会话。

所有接口只通过 loopback 暴露。`agents/connect` 还额外校验请求来源必须是 loopback。

## 10. 事件订阅

```bash
shendu events watch --agent codex
shendu events watch --agent codex --after 123 --json
```

底层为 SSE：

```text
GET /api/v1/events/stream?after=<cursor>
```

Web UI 收到事件后使用 250ms 防抖刷新；SSE 不可用时回退到 10 秒轮询。

## 11. Workspace 迁移与备份

```bash
shendu workspace export --output shendu-workspace.json
shendu workspace import shendu-workspace.json
shendu workspace backup
shendu workspace restore <backup.db> --yes
shendu workspace prune --keep 7
```

Workspace JSON 包含结构化任务数据和 Artifact 元数据，但不包含附件、转录二进制、Token 或 Lease。

SQLite 备份同样不包含 `attachments/` 和 `transcripts/`；必须另行备份这两个目录。

## 12. 当前限制

- 只支持同机 Agent；
- 不提供 VPS、公网域名或远程访问；
- 不提供用户账号、多用户和多设备同步；
- 不自动捕获完整会话；
- hooks、日志导入和自动会话导入尚未实现；
- 本地 Owner 读接口和导入接口依赖“本机可信”安全模型；
- Token 撤销与轮换 UI、细粒度 scopes 尚未实现。
