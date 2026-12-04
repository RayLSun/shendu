# 神都本地版架构

## 1. 架构目标

本地版优先保证：

- 跨平台单二进制分发；
- 本地数据自主；
- 低运维成本；
- Agent 通过稳定协议接入；
- 任务事实与 3D 展示解耦；
- 后续云端版可复用领域模型和 API 语义。

## 2. 技术栈

| 层 | 技术 | 说明 |
|---|---|---|
| HTTP 服务 | Go 标准库 `net/http` | 无额外 Web 框架 |
| 数据库 | SQLite | 单文件、本地事务、WAL |
| CLI | Go | 与服务端同二进制 |
| MCP | Go，stdio JSON-RPC | 14 个 Agent 工具 |
| 协议 | OpenAPI 3.1 | 运行中由 `/openapi.yaml` 提供 |
| SDK | Go `pkg/client`、`pkg/model` | 与本地 API 同步 |
| Web | React + TypeScript + Vite | 浏览器 UI |
| 城市渲染 | React + TypeScript + 程序化 SVG | 等距低多边形沙盘；无 WebGL |
| 实时刷新 | SSE + 轮询兜底 | 250ms 防抖，10 秒兜底轮询 |
| 资源打包 | `go:embed` | Web 构建产物和 OpenAPI 嵌入二进制 |
| 测试 | Go `testing` | Store、API、CLI、MCP 测试 |

Go 被选为第一版主语言的主要原因是跨平台单二进制、并发 HTTP 服务、标准库能力和低部署成本。Node/Python 仍需运行环境；Rust 更适合作为后续更高性能组件的候选，而不是当前快速验证任务内核的最短路径。

## 3. 进程、接口与目录

```text
Browser ───────────────┐
Agent CLI ──HTTP──┐    │
MCP stdio ──HTTP──┼────┴──> 127.0.0.1:8787
REST/SDK ───HTTP──┘             |
                                v
                         SQLite + 本机文件
```

接口：

- CLI：`shendu init --auto`、`attach --auto`、`service ...`、`doctor`、`run`、`hook`、`project`、`event`、`task ...`、`checkpoint`、`handoff`、`workspace ...`；
- REST：`/api/v1/*`；
- OpenAPI：`/openapi.yaml`；
- stdio MCP：`shendu mcp --agent <name>`；
- Go SDK：`pkg/client`；
- Web UI：由同一 Go 服务提供。

本地版硬性拒绝非 loopback 监听地址。

典型数据目录：

```text
<os.UserConfigDir()>/shendu/
├── shendu.db
├── shendu.log
├── attachments/
├── transcripts/
├── backups/
└── agents/
    └── codex.json
```

凭证目录为 `0700`，Token 文件为 `0600`。

## 4. 代码结构

```text
cmd/shendu/              程序入口
internal/adapter/        Agent 能力探测、生命周期事件翻译和配置安装
internal/api/            HTTP 路由、认证、SSE、静态资源；store.go 定义 API 依赖的 Store 接口
internal/cli/            CLI、自动启动、凭证管理、备份命令
internal/city/           确定性城市布局与依赖道路数据
internal/domain/         领域模型和请求/响应结构
internal/mcp/            stdio MCP Server 和工具定义
internal/schemagen/       从 pkg/model 生成 Agent Event JSON Schema
internal/store/          SQLite schema、读写、租约、附件、备份、导入导出
internal/webui/          Web 构建产物嵌入
pkg/client/              Go SDK
pkg/model/               SDK 数据模型
web/                     React/Vite + 程序化 SVG 等距渲染前端
docs/                    产品、接入和架构文档
openapi.yaml             OpenAPI 源文件
schema/agent-event.schema.json  Agent Event 合同的 JSON Schema（生成物，勿手改）
```

修改 OpenAPI 后必须同步内嵌副本：

```bash
cp openapi.yaml internal/api/openapi.yaml
```

修改 `pkg/model` 中的 Agent Event 类型或 payload 合同后，必须重新生成 JSON Schema：

```bash
go generate ./internal/schemagen
```

`internal/api/store.go` 的 `Store` 接口是 HTTP API 实际消费的持久化边界（35 个方法），
`*store.Store` 以编译期断言满足它。`shendu-cloud` 的 PostgreSQL 实现只需实现这一接口；
SQLite 文件级操作（备份、恢复、清理）不在接口内，继续留在 `*store.Store`。

## 5. 数据模型

核心表：

- `workspaces`
- `agents`
- `agent_tokens`
- `tasks`
- `subtasks`
- `executions`
- `project_links`
- `agent_sessions`
- `agent_events`
- `leases`
- `events`
- `decisions`
- `artifacts`
- `handoffs`
- `task_dependencies`

所有业务实体带 `workspace_id`。当前本地版只创建一个默认 Workspace，但查询和 Token 认证仍校验 Workspace 边界。

关键约束：

- Task 的 `(workspace_id, slug)` 唯一；
- Token 只保存 SHA-256 哈希；
- Event 可带 `request_id`，在 Workspace 内建立唯一索引；
- Agent Token 绑定 Workspace 和 Agent；
- ProjectLink 将一个项目锚点稳定绑定到一个 Task，`(workspace_id, project_key)` 唯一；
- AgentSession 通过 `(workspace_id, agent_id, host_id, external_session_id)` 隔离不同主机的同名会话；
- AgentEvent 使用 `(workspace_id, idempotency_key)` 唯一，重放不会重复建楼、建房或追加日志；
- Lease 指向具体 Execution；
- Handoff 可以关联具体 Execution，也可仅归属 Task；
- `task_dependencies` 禁止自依赖并记录语义依赖边；
- 附件和转录属于本机文件，数据库保存 Artifact 元数据。

## 6. Agent 接入与事件写路径

用户侧统一执行：

```bash
shendu init --auto
```

`internal/adapter` 负责识别当前宿主并探测可验证能力，用户不需要手工选择接入级别：

| 级别 | 接入方式 | 当前实现与边界 |
|---|---|---|
| A | 原生生命周期 hooks | Codex hooks Adapter（当前实测 `0.171.0-alpha.13`，覆盖 4 个事件）；Hermes hooks Adapter（3 个事件，不装结束 hook）；DSH hooks Adapter（通过 `@deepseek-ai/dsh-hooks-codex` 桥接读取 Codex 方言配置，3 个事件）。三者都会同时写入常驻指令 |
| B | 进程包装器 | `shendu run`；覆盖被包装进程的启动、工作轮次和结束 |
| C | MCP/CLI/REST 主动上报 | 其他具备真实主动调用能力的宿主，以及旧 Codex 运行时；是否记录取决于 Agent 实际调用工具 |

能力判断必须基于证据，品牌名称只用于选择 Adapter。身份、当前 runtime、候选发现、能力探测和运行时验收是五层不同状态。Hermes 的 A 级要求版本和 hooks 管理 help 契约；Codex 的 A 级要求当前 runtime 无歧义、版本门槛和 `features list` hooks 能力声明确认，安装后还必须 trusted 并用全新会话产生匹配的新鲜事件。`codex-cli 0.139.0` 曾报告 hooks stable，但普通会话未实际执行用户生命周期 hooks，因此仍降级为 C。DSH 的 A 级要求桥接包 `@deepseek-ai/dsh-hooks-codex` 已安装；桥接从 profile 的 patch 层挂载，该文件对 Electron 独占管理的 desktop profile 同样可写；未安装桥接时回退为 B 级并提示如何升级。未知 MCP 宿主只输出配置指引，不自动修改未知格式的配置。

安全顺序固定为：解析项目锚点、检查服务、建立凭证、验证标准事件写入、最后安装 Adapter。服务、凭证或写路径失败时不能留下指向不可用服务的 Agent 配置。`--dry-run` 零配置写入、零凭证申请、零真实业务事件。

所有 Adapter 最终都调用同一个 `POST /api/v1/agent-events` 写入标准事件。关键建楼语义：

- `session.started` 只建立或更新 AgentSession，不创建 Task 和 Execution；
- 第一次实质 `turn.started` 才创建或复用 Task，并创建 Execution 房间；
- 同一项目的新 session 复用 Task、新建 Execution；恢复旧 session 复用原 Execution；
- `session.ended` 只关闭已有房间；
- 完整会话正文不自动捕获，日志和转录仍通过显式导入补充；
- hooks 只记录生命周期和有限摘要，不自动 claim 任务、生成语义 checkpoint 或交接包。

对 Codex 而言，配置存在（已安装）、官方清单 trusted（已信任）和全新会话产生事件（已运行时验证）是三个不同阶段。MCP 注册成功只表示宿主可以发现神都工具，不等于 Agent 会自动调用，也不等于神都已经捕获完整会话。

### 接入策略：适配器与共享内核的边界

原则：**适配器 = 识别 + 插头 + 用户手册；其余一切共享。** 新增宿主时只允许改动前三者。

宿主决定、必须按宿主定制的三件事：

| 定制点 | 内容 | 代码位置 |
|---|---|---|
| 识别证据 | 环境变量、可执行文件、版本与契约探测、桥接包是否存在 | `capability.go` 的探测与 `case` |
| 插头形态 | 宿主接受的生命周期挂载方式 | 各安装器（见下表） |
| 用户手册 | 安装后必须由用户完成的步骤与验证命令 | `attachNextSteps` 输出的 `next_steps` |

| 宿主 | 插头形态 | 当前级别 |
|---|---|---|
| Codex | `~/.codex/hooks.json` 中的命令 | A |
| Hermes | `HERMES_HOME/config.yaml` 中的命令 | A |
| DSH | profile patch 层挂载桥接，桥接读取 Codex 方言 hooks 文件；MCP 由 Desktop 界面添加 | A（需桥接包） |
| pi | `~/.pi/agent/extensions/shendu/index.ts`（pi 自动发现的 TypeScript 扩展，嵌入资源）+ `pi mcp add` | A |
| Claude Code | `~/.claude/settings.json` 中的命令（与 Codex 同方言，复用其安装器）+ `claude mcp add` | A |
| 其他 | `shendu run` 包装进程 / 手动 MCP | B / C |

Claude Code 的 hooks 与 Codex 完全同方言，适配器只增加配置路径与三事件集合；pi 没有配置式 hooks，只能通过扩展接口接入，因此它是唯一需要随二进制分发非 Go 工件的宿主。两者的运行时验收仍待真实会话确认。

宿主无关、禁止按宿主复制的部分：

- Agent Event 合同与任务语义（`schema/agent-event.schema.json`、`pkg/model`）；
- 状态机与验证信号：`restart_required` → `verification_required` → `ready`，以 `runtime_observed` 和 `mcp_initialized_at` 为准；
- 安全规则：只修改带受管标记的内容、首次修改前备份、幂等、`--dry-run` 零写入；
- 基础设施：凭证签发、服务自启、outbox 暂存与补发。

新增宿主的检查清单：

1. 探测证据必须真实可执行，品牌名只用于选择适配器；
2. 优先复用现有方言的安装器（DSH 直接复用 Codex 方言安装器），只有插头形状确实不同才新写；
3. 宿主知识只写在适配器里，`shendu-init` skill 和文档不复制宿主分支；
4. 宿主只提供代码接口时（如 pi 扩展），工件作为嵌入资源随二进制分发，不引入额外构建步骤或依赖；
5. 运行时验收以真实事件为准，配置存在不等于接入完成。

## 7. 任务生命周期

```text
planned
   |
   +--> runtime_observed --> ready
   +--> verification_required
   |      |
   |      v
   +--> active <--> blocked
          |
          +--> review
          |      |
          +------+--> done
                         |
                         v
                      archived
```

当前实现允许任务创建为合法状态，并在 Claim 时进入 `active`。Checkpoint 更新进度和相关状态；Handoff 释放租约；Complete 将任务标记为 `done`。更严格的任意状态迁移 API 仍在后续范围。

## 8. 租约与写并发

Claim 默认创建 30 分钟租约和对应 Execution。

规则：

- 同一 Task 同时只能有一个有效租约；
- 只有持有有效租约的 Agent 可以写 Checkpoint/Handoff/Release/Complete；
- Heartbeat 延长当前 Agent 的租约；
- 租约过期后，其他 Agent 可以 Claim 并接管；
- Handoff 默认释放租约，使下一位 Agent 可以立即领取；
- 相同 Agent 与相同幂等键重放 Claim 返回原结果。

## 9. 幂等

写接口支持：

```http
Idempotency-Key: <stable-key>
```

相同 Workspace 和相同 key 的重放请求返回第一次写入产生的结果或事件，不重复追加业务记录。客户端在重试时不应生成新的 key。

## 10. 认证与安全边界

- 服务只监听 loopback；
- Agent 写操作需要 Bearer Token；
- `agents/connect` 只接受 loopback 来源；
- Token 明文只在 connect 响应中出现一次；
- 数据库只保存 Token 哈希；
- Token 文件权限为 `0600`；
- 导出包不包含 Token 和 Lease。

本地读接口、工作区导入导出接口依赖本机可信环境，不提供公网级认证。因此不能把本地版改成 `0.0.0.0` 对外服务；CLI 会拒绝此类监听配置。

## 11. 导入、附件与备份

Workspace JSON 导出包含：

- Workspace；
- Agent 元数据；
- Task、Subtask、Execution；
- 全部 Event；
- Decision、Artifact 元数据、Handoff；
- TaskDependency；
- ProjectLink、AgentSession 和 AgentEvent。

Workspace JSON 不包含：

- Agent Token；
- 活跃或历史 Lease；
- 附件二进制；
- 转录二进制。

导入会替换当前 Workspace 业务数据。导入后，Agent 必须重新执行：

```bash
shendu connect --agent <name> --kind <kind>
```

SQLite 备份默认每 24 小时执行，保留 7 份；支持手动备份、恢复和清理。SQLite 备份同样不包含 `attachments/` 与 `transcripts/` 文件，这两类内容必须单独备份。

## 12. 城市生成

`internal/city` 只消费语义数据，不读取前端坐标。

当前规则：

- 中央宫殿固定为 `23 × 20 × 17` 世界单位；
- 每栋楼与宫殿边缘的净空至少为 `max(16, 2 × max(building.width, building.depth))` 世界单位；
- Task 按 `created_at`、再按 ID 稳定排序；
- 先放置旧任务，后放置新任务；
- 新任务通过哈希候选地块和碰撞探测寻找位置；
- 已放置建筑不会因新任务加入而移动；
- 首环半径为 `44`，环间距为 `22`，常规使用 8 个环带后继续向外扩展；
- Scale 决定建筑体量与高度；
- District、Task ID、Title 决定六类建筑原型；
- 高优先级或 landmark 任务显示为地标；
- TaskDependency 作为语义边返回，前端绘制道路；
- 返回的 `buffer` 字段为宫殿净空提示值 `40`；
- Web 端将同一份城市语义数据投影为程序化 SVG 等距场景，不另建一套手工坐标或模型数据。

## 13. HTTP API

完整机器可读协议见 `openapi.yaml`；运行中通过 `/openapi.yaml` 提供。主要路由：

```text
GET   /healthz                         # service/local_only/protocol_version 身份握手
GET   /api/v1/agent-runtime-observation
POST  /api/v1/service/shutdown          # ownership token，受控停止内部入口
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

## 14. Web 实时刷新

- 前端订阅 `/api/v1/events/stream`；
- 收到事件后在 250ms 防抖窗口结束时刷新城市和任务数据；
- SSE 断线时保留 10 秒轮询兜底；
- 状态条会显示 `LOCAL · LIVE` 或 `LOCAL · POLL`；
- 当前使用 SSE，没有 WebSocket。

## 15. 构建与验证

推荐构建：

```bash
make build
```

等价的完整步骤：

```bash
cd web
pnpm install --frozen-lockfile=false
pnpm build
cd ..
go build -trimpath -o bin/shendu ./cmd/shendu
```

验证：

```bash
go test ./... -count=1
go vet ./...
./bin/shendu init --auto --dry-run --json
./bin/shendu service status --json
make package
make smoke
git diff --check
```

Web 构建产物是生成物，不提交到 Git。新克隆仓库必须先执行 `make build`，否则直接 `go build` 只能嵌入占位资源。

## 16. 当前未实现

- 用户账号、多租户和多设备同步；
- PostgreSQL 云端服务；
- VPS/公网部署和 `shendu.aibuy168.cn` 接入；
- 自动捕获完整 Agent 会话；
- 日志导入和自动转录导入；
- 细粒度 scopes 管理界面；
- Token 撤销与轮换 UI；
- 云端正版 `shendu-cloud`。
