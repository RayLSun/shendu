# Agent 接入指南

## 1. 接入模型

本地版把「用户操作」和「宿主能力」分开：

```text
用户统一动作
    │
    ▼
shendu init --auto
    │
    ├─ 探测当前 Agent 的可验证能力
    ├─ 自动选择 A / B / C
    ├─ 安装安全的 Adapter，或输出降级路径
    └─ 通过标准 Agent Event 验证写入链路
```

所有 Agent 最终都汇入同一套任务语义和事件合同：

```text
CLI / MCP / REST / hook / process wrapper
                    │
                    ▼
          标准 Agent Event
                    │
                    ▼
       Task / Execution / Event 核心
```

- **Task = 大楼**：一个持续性的项目或工作流；
- **Subtask = 楼层**：项目中的一个子任务；
- **Execution = 房间/施工记录**：一次 Agent 执行或会话；
- **Event = 施工日志**：追加写入的状态和关键动作。

生命周期 hooks 可以自动记录有限的生命周期事件和摘要；MCP、CLI 和 REST 是主动写入接口。它们都不会读取或抓取完整聊天记录，完整会话正文只有用户显式导入转录时才会保存。

## 2. 前置条件

- macOS、Windows 或 Linux；
- 已获得对应平台的 `shendu` 可执行文件；
- Agent 与神都运行在同一台机器；
- 默认端口 `8787` 未被占用；
- 从源码构建时使用 Go 1.24+、Node.js 22+ 和 pnpm。

从源码构建：

```bash
make build
```

构建产物为 `./bin/shendu`。该命令会先构建 Web UI，再把页面资源嵌入 Go 二进制。

本地开源版只允许 `127.0.0.1` 或其他 loopback 地址，不提供 VPS、公网域名、远程自托管或多设备同步。

## 3. 统一初始化：`init --auto`

在目标 Agent 可调用的 Shell 中，先执行只读预览：

```bash
/absolute/path/to/shendu init --auto --dry-run --json
```

确认后执行：

```bash
/absolute/path/to/shendu init --auto
```

如果 `init` 已确认 Agent 和技能目录，再安装对应技能：

```bash
/absolute/path/to/shendu skill install --agent <detected-agent>
```

未知 Agent 使用：

```bash
/absolute/path/to/shendu skill install --agent <name> --target-dir /path/to/agent/skills
```

`init --auto` 会：

1. 识别当前 Agent；如果环境信号不足，可用 `--agent NAME` 修正；
2. 解析项目锚点；
3. 检查本地服务，必要时按目标 loopback 地址自动启动；
4. 首次运行时创建配置目录和 Agent 凭证；
5. 探测可验证的 hooks、MCP、Shell 和进程包装能力；
6. 自动选择当前最高可靠的 A/B/C 级别；
7. 通过标准事件入口写入一个 `session.started` 测试事件，验证认证和写路径；
8. 安装 Adapter，或输出准确的降级说明；
9. 分成 `identity_status`、`transport_modes`、`verification` 和 MCP 阶段报告；最终状态可为 `ready`、`restart_required`、`trust_required`、`verification_required`、`identity_required`、`manual_mcp_required` 或 `wrapped_process_required`。

安全边界：

- `--dry-run` 不写神都配置、不申请凭证、不发送真实业务事件，并跳过可能写宿主日志/state 的 Codex app-server trust 探测；未执行的验证标为 deferred，而不是支持/不支持；
- 服务不可达、凭证无效或事件写路径失败时，不留下指向黑洞的 Agent 配置；
- 安装是最后一步，测试失败不会先修改 Agent 配置；
- 测试事件使用 `session.started`，只建立会话记录，不创建建筑或房间。

`attach --auto` 仍然保留为底层能力探测和安装入口；`connect` 保留为底层凭证命令。普通使用不需要直接调用它们。

### 身份、runtime 与证据

以下概念必须分开：

- **宿主身份**：来自显式 `--agent`/`SHENDU_AGENT` 或非空环境线索；多品牌冲突返回 ambiguity，不按固定优先级静默选择；
- **当前 runtime**：实际可执行文件候选；显式 `--executable` 优先，但不是能力证明；
- **候选发现**：PATH、App bundle、DSH 安装目录等只产生候选；
- **能力探测**：版本、help、features、hooks 管理命令必须实际成功；
- **运行时验收**：只有匹配 agent+adapter（能从环境推导出 session 时还必须匹配 session）的新鲜生命周期事件才可用于 ready。`runtime_observed=true` 但 `runtime_session_matched=false` 仍保持 `verification_required`。

每个证据新增 `attempted/stage/reason/candidate_source`。`available=false` 不再混同“未尝试”“候选不存在”“执行失败”“help 不支持”和“支持但未验证”。`attach-probe` 只证明认证和写路径，不能解锁 hooks 运行时验收。

### `verification_required`

配置存在、trusted 或 attach-probe 成功之后，如果还没有匹配的新鲜 runtime event，`init` 返回 `verification_required`。下一步是在全新的 Agent 会话中完成一次真实任务，收到匹配 `agent + adapter` 的事件后再运行 `shendu init --auto --json`；不要为了刷新状态反复 init。

## 4. A/B/C 能力分级

| 级别 | 能力 | 记录方式 | 当前状态 |
|---|---|---|---|
| A | 原生生命周期 hooks | Adapter 解析 hooks 并转换为标准事件 | Hermes 需版本+hooks 管理契约；Codex 需无 runtime ambiguity、版本门槛、features 和 trusted；当前实测 Codex `0.171.0-alpha.13`；DSH 需已安装 `@deepseek-ai/dsh-hooks-codex` 桥接 |
| B | 进程包装器 | `shendu run --agent NAME --name DISPLAY -- <command>` | Generic、DeepSeek、WorkBuddy 默认路径 |
| C | MCP、CLI、REST 主动上报 | Agent 主动调用 `agent_event` 或任务工具 | 旧 Codex 运行时及其他主动接口宿主 |

选择原则：

1. 有已验证原生 hooks 时优先 A；
2. 没有 hooks 但有真实可验证 MCP 能力时使用 C；
3. 其余可靠能力使用 B；
4. 没有 Shell、包装器、工具接口或日志的 Agent 无法被实时捕获，只能由用户或 Agent 主动调用 C 级接口。

品牌名称只用于选择 Adapter，不能证明能力可用。例如：

- 找到 `hermes` 可执行文件或 Hermes 运行环境，才可能判断 A；
- Codex 的 A 级能力由版本门槛与 `features list` hooks 能力声明确认；安装后还必须通过官方 app-server `hooks/list` 的 trusted 检查，并在全新会话中完成运行时验收；trusted 是运行前置条件；
- 旧 Codex 即使有 MCP 管理命令，也不会被误判为自动 hooks；
- 未知宿主即使看起来支持 MCP，也只输出配置指引，不会擅自修改未知配置；
- Generic/DeepSeek/WorkBuddy 默认保持 B，只有真实可验证的 MCP 信号才允许升为 C。

### Hermes hooks

Hermes A 级要求 `hermes --version` 成功且 `hermes hooks --help` 展示可用的 hook 管理契约。仅存在 executable 或 `HERMES_*` 环境变量只产生候选，不承诺 A。当前安装的生命周期 hook：

```text
on_session_start -> session.started
pre_llm_call      -> turn.started
post_llm_call     -> turn.completed
```

不安装 `on_session_end`，因为 Hermes 当前版本的结束 hook 时机不可靠，可能被每个工作轮次触发。Hermes 配置更新会：

- 保留未知 YAML 字段和用户 hooks；
- 只更新由神都管理的命令；
- 在首次真实修改前备份配置；
- 重复执行保持幂等。

首次使用 hooks 时，需要按 Hermes 的安全机制接受 hooks，例如：

```bash
hermes --accept-hooks chat
```

或设置 `HERMES_ACCEPT_HOOKS=1`。具体以当前 Hermes 版本的提示为准。

### Codex 生命周期 hooks

Codex 的 A 级能力判定需要：

1. 当前 runtime 候选没有多路径 ambiguity，或用户显式提供了 `--executable`；
2. 当前运行版本属于运行时验证范围；
3. `codex features list` 显示 hooks 可用。

如果 PATH 与 ChatGPT.app 提供不同 executable，神都不会用 App bundle 的版本覆盖 PATH 运行时；报告 ambiguity 并等待显式选择。

判定后，安装的 hooks 还必须通过 Codex 官方 app-server 的 `hooks/list` 确认为 trusted，并在全新会话中实际产生生命周期事件。trusted 是运行前置条件，不是 A 级分类门槛。

当前已验证运行时为 `codex-cli 0.171.0-alpha.13`；精确兼容门槛以 `internal/adapter/capability.go` 为准。`codex-cli 0.139.0` 虽然曾报告 hooks stable，但普通会话没有实际执行用户生命周期 hooks，因此不能据此宣称 A 级。多候选或 runtime 不确定时使用：

```bash
./bin/shendu init --auto --agent codex --kind codex --executable /absolute/path/to/codex
```

神都安装的生命周期映射：

```text
SessionStart      -> session.started
UserPromptSubmit  -> turn.started
Stop              -> turn.completed
SessionEnd        -> session.ended
```

安装会安全合并 `~/.codex/hooks.json`，只更新带 `--managed-by shendu` 的 handlers，并保留未知字段和其他 hooks。安装不等于运行：

- **已安装**：配置文件存在；
- **已信任**：Codex 的官方 hook 清单显示 trusted；
- **已运行时验证**：在全新 Codex 会话中实际产生生命周期事件。

当前已打开的会话不会热加载新 hooks。配置或更新后必须新建 Codex 会话，并在 Codex 内审查批准。不要手工伪造 hook hash；Codex 才是信任状态的权威来源。trusted 之后仍需 `runtime_observed=true` 才能返回 ready。

运行时，`SessionStart` 只建立 AgentSession，第一条用户 Prompt 才创建或复用 Task 并创建 Execution。hooks 只记录生命周期和有限摘要，不会自动生成语义检查点、决策或交接包。

如果还需要 Agent 主动调用 `task_context`、`task_checkpoint`、`task_handoff` 等工具，可以额外配置 stdio MCP；MCP 是可选主动语义接口，不是 A 级 hooks 的替代品。

### DSH hooks（Desktop）

DSH 通过桥接插件 `@deepseek-ai/dsh-hooks-codex` 支持 Codex 方言的 hooks，事件为 `SessionStart`、`UserPromptSubmit`、`Stop`
（没有 `SessionEnd`）。桥接从 profile 的 patch 层 `~/.dsh/profiles/<profile>/cordis.patch.yml` 挂载，该文件对 Electron
独占管理的 `desktop` profile 同样可读写。当桥接包已安装时，`init --auto --agent deepseek-harness` 判为 A 级 `dsh-hooks`：

1. 写入 DSH 专用 hooks 文件 `<配置目录>/dsh/hooks.json`（agent 名为当前 Agent，超时 30 秒，为服务冷启动留出时间）；
2. 在 patch 层中幂等地加入 `id: shendu-hooks-codex` 的条目，`configPath` 指向该文件；首次修改前备份，保留用户的所有条目；
3. DSH 只在进程启动时读取 patch 层，安装后必须重启 DSH Desktop，状态为 `restart_required`。

hook 事件由 `shendu hook codex` 发出，运行时验收按 `codex-hooks` 适配器名匹配。profile 名默认 `desktop`，可用 `SHENDU_DSH_PROFILE` 覆盖。
桥接未安装时回退为 B 级进程包装。

### B 级进程包装器

没有可安全安装的原生接口时，可以显式包装 Agent 进程：

```bash
/absolute/path/to/shendu run \
  --agent generic \
  --name "我的 Agent 会话" \
  -- <agent-command>
```

包装器会记录：

- `session.started`；
- 进程启动对应的 `turn.started`；
- 正常或异常退出对应的 `turn.completed`；
- 包装进程结束对应的 `session.ended`。

这只记录进程生命周期，不记录 Agent 的完整对话内容。

### C 级主动接口

支持 CLI、MCP 或 REST 的 Agent 可以使用：

- CLI 任务工具；
- stdio MCP 的 14 个工具；
- `POST /api/v1/agent-events`；
- REST 任务写入接口。

## 5. 可以直接交给 Agent 的初始化命令

把绝对路径替换为你机器上的实际路径，然后在目标 Agent 的 Shell 中执行：

```bash
/absolute/path/to/shendu init --auto
```

初始化完成后，再使用 `task list`、`task context`、`task claim`、`checkpoint` 和 `handoff` 进入任务工作流。Codex hooks Adapter（当前实测 `0.171.0-alpha.13`）安装 hooks 后，需要新建会话并完成宿主内的信任审批。

## 6. 可选 stdio MCP 配置

stdio MCP 用于主动任务工具和语义上报，不是 Codex A 级 hooks 的默认安装项。对于需要 MCP 的客户端，使用标准配置：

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

不同 MCP 客户端的配置位置和字段可能不同，但核心都是启动：

```text
<shendu 绝对路径> mcp --agent <已接入的 Agent 名>
```

当前 MCP 工具：

| 工具 | 作用 |
|---|---|
| `agent_event` | 写入标准 Agent 生命周期事件 |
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

## 7. Agent Event 合同与自动建楼

标准事件类型：

```text
session.started
turn.started
turn.completed
session.ended
checkpoint.recorded
subtask.created
subtask.updated
decision.recorded
artifact.registered
handoff.created
```

机器可读的合同见 `schema/agent-event.schema.json`（JSON Schema 2020-12）。信封由 `pkg/model` 的 Go 类型生成，
`allOf` 按 `event_type` 声明服务端读取的 payload key；`required` 与服务端实际拒绝的缺失字段一致。
非 Go 客户端应直接以该文件为准，不要从 OpenAPI 或 Go 代码反推。改动合同后运行 `go generate ./internal/schemagen` 重新生成。

关键语义：

- `session.started` 只建立 AgentSession，不创建大楼、不创建房间；
- 第一次实质 `turn.started` 才创建或复用 Task，并创建 Execution；
- 同一项目的新 session 复用 Task、新建房间；
- 恢复已经结束的外部 session 时复用原房间；
- `turn.completed` 只保存有限长度摘要，不保存完整对话；
- `session.ended` 只关闭已有房间，不创建建筑；
- 同一事件重放由幂等键去重，不重复创建 Task、Execution 或 Event；
- 不同主机通过 `host_id` 隔离同类外部 session ID。

项目锚点优先级：

1. 向上查找 `.shendu/project.json`；
2. Git 仓库根目录和 canonical origin；
3. 显式 `project_key`；
4. cwd 本地路径。

已有 Task 可以使用：

```bash
/absolute/path/to/shendu project link --task-id <task-id>
/absolute/path/to/shendu project links
```

绑定任务和项目锚点，避免同一项目因为不同会话重复建楼。

## 8. 凭证位置与权限

凭证目录权限为 `0700`，凭证文件权限为 `0600`。

典型路径：

| 系统 | 路径 |
|---|---|
| macOS | `~/Library/Application Support/shendu/agents/<agent>.json` |
| Windows | `%AppData%\shendu\agents\<agent>.json` |
| Linux | `~/.config/shendu/agents/<agent>.json` |

数据库、日志和文件目录：

```text
<配置目录>/shendu.db
<配置目录>/shendu.log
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

## 9. Agent 常用命令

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

## 10. 推荐给 Agent 的工作约束

- 开始前必须读取 `task context`；
- 不要只依据当前聊天记录继续工作；
- 开始写入前先 `claim`；
- 每个明确阶段结束后立即 `checkpoint`；
- 长任务定期 `heartbeat`；
- 正常结束必须写 `handoff`；
- 失败尝试、风险和未完成项必须明确记录；
- 绝不伪造未实际完成的工作；
- 不把 API Key、密码、Cookie、私钥写入任务或交接。

## 11. REST 接入与 OpenAPI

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
POST  /api/v1/agent-events
POST  /api/v1/project-links
GET   /api/v1/project-links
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

除本机回环上的读取和 `agents/connect` 外，远程访问必须携带 Agent Bearer Token。本地版不会监听公网地址。

## 12. 事件订阅与备份

```bash
shendu events watch --agent codex
shendu events watch --agent codex --after 123 --json
```

底层为 SSE：

```text
GET /api/v1/events/stream?after=<cursor>
```

Web UI 收到事件后使用 250ms 防抖刷新；SSE 不可用时回退到 10 秒轮询。

```bash
shendu workspace export --output shendu-workspace.json
shendu workspace import shendu-workspace.json
shendu workspace backup
shendu workspace restore <backup.db> --yes
shendu workspace prune --keep 7
```

Workspace JSON 包含结构化任务数据、ProjectLink、AgentSession、AgentEvent 和 Artifact 元数据，但不包含附件、转录二进制、Token 或 Lease。

SQLite 备份同样不包含 `attachments/` 和 `transcripts/`；必须另行备份这两个目录。

## 13. 服务与发布边界

### 服务不在时事件去哪了

`init --auto`、`shendu mcp` 和所有 hook 在发送前都会检查本地服务，未运行时自动拉起（`--no-start` 可关闭）。
如果服务仍不可达（端口被其他程序占用、启动失败、发送超时或 5xx），事件不会丢弃：它被写入
`<配置目录>/outbox/`，hook 正常退出，不干扰 Agent 会话。下一次任何 shendu 命令确认服务健康后，
会按事件发生时间顺序补发；服务端按 `Idempotency-Key` 去重，重复补发不会产生重复建筑或事件。
4xx 拒绝（例如凭证失效、事件冲突）不会被暂存，因为它重试也不会成功，会直接报错。
outbox 上限 1000 条，超过时丢弃最旧的事件。

### 登录自启

服务不会随系统登录自动启动。不通过 MCP 接入的 Agent（例如 DSH 包装进程）建议手动配置一次：
Windows 在 `shell:startup` 目录放一个指向 `shendu.exe service start` 的快捷方式；
macOS 添加一个 `RunAtLoad` 的 LaunchAgent；Linux 添加 `systemctl --user enable` 的用户单元。
三者都执行同一条命令：`shendu service start`。

自动启动和 service 命令只管理带 ownership 文件的实例。`/healthz` 必须返回 `service=shendu`、`local_only=true` 和兼容的 `protocol_version`；错误服务 200、legacy health、旧协议和未知端口占用会给出不同诊断，且不会 kill 任意 PID。

```bash
./bin/shendu service status --json
./bin/shendu service start
./bin/shendu service stop
./bin/shendu service restart
```

本地发布候选可通过 `make matrix`、`make package` 生成带 Web 资源的 macOS/Linux/Windows 包与 checksum；CI 在临时 HOME 中验证首命令、dry-run 和 Web 资源。public release、真实 Windows 实机、真实 DSH MCP 调用和真实新宿主端到端会话仍需单独验收，不能因本地 build 通过而宣称已经发布或所有宿主已接入。

## 14. 当前限制

- 只支持同机 Agent；
- 本地版不提供 VPS、公网域名、反向代理或远程访问；
- 不提供用户账号、多用户和多设备同步；
- 不自动捕获完整 Agent 会话；
- Hermes hooks 有实现的 Adapter，但日志导入和自动转录导入仍未实现；
- Codex hooks（当前实测 `0.171.0-alpha.13`）只记录生命周期和有限摘要，不会自动 claim、生成语义 checkpoint 或交接包；
- Codex MCP 只提供主动工具，不能替代 Agent 对工具的实际调用；
- 本地 Owner 读接口和导入接口依赖“本机可信”安全模型；
- Token 撤销与轮换 UI、细粒度 scopes 尚未实现。
