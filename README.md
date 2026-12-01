# 神都（ShenDu）

神都是一个 Agent 无关的持久任务城邦：把持续性项目变成大楼，把子任务变成楼层，把 Agent 的每次执行变成房间。

第一版专注三件事：

- 任务记录；
- 跨 Agent 交接；
- 由语义数据自动生成的等距城市沙盘。

## 当前实现状态

本地开源版 `shendu-core` 的本地垂直切片已经可用：

- Go 单二进制本地服务，内嵌 React Web UI；
- SQLite 本地存储；
- CLI、本地 REST、stdio MCP、OpenAPI 和 Go SDK；
- 统一入口 `shendu init --auto`，按可验证能力自动选择 A/B/C 接入级别；
- 标准 Agent Event 合同、幂等事件写入、ProjectLink 和 AgentSession；
- Hermes A 级生命周期 hooks Adapter；
- Codex A 级生命周期 hooks Adapter（当前实测运行时为 `codex-cli 0.171.0-alpha.13`；精确兼容门槛以代码为准）；
- 未通过已验证运行时门槛的旧 Codex 诚实降级为 C 级主动上报；
- Generic/DeepSeek/WorkBuddy 的 B 级 `shendu run` 包装路径；
- 14 个 MCP 工具；
- Task、Subtask、Execution、Event、Decision、Artifact、Attachment、Handoff 和 ProjectLink；
- Claim、Heartbeat、Checkpoint、Handoff、Release、Complete；
- 租约冲突、过期接管和幂等重放；
- JSON/JSONL 会话转录显式导入；
- SQLite 自动/手动备份、恢复和清理；
- Workspace JSON 导出/导入；
- Task 依赖关系与城市道路；
- SSE 实时刷新、250ms 防抖和 10 秒轮询兜底；
- Web 搜索、城区/状态筛选和完整建筑档案；
- React + TypeScript + 程序化 SVG 等距沙盘，无 WebGL 依赖；
- 四分之一圈旋转、滚轮缩放、Shift 拖拽平移和双击复位。

本地版只监听 `127.0.0.1` 或其他 loopback 地址，不提供 VPS、公网域名、远程自托管、多设备同步或多用户账号系统。这些属于未来的 `shendu-cloud`，不属于本仓库的本地版边界。

## 快速开始

要求：Go 1.24+、Node.js 22+、pnpm。

```bash
make build
```

先在目标 Agent 的 Shell 中预览，不会写配置、申请凭证或发送真实事件：

```bash
/absolute/path/to/shendu init --auto --dry-run --json
```

确认能力报告后执行统一初始化：

```bash
/absolute/path/to/shendu init --auto
```

`init --auto` 会：

1. 从当前环境识别 Agent，也可用 `--agent NAME` 修正；
2. 检查本地服务，未启动时按目标 loopback 地址自动启动；
3. 首次运行时自动创建配置目录和 Agent 凭证；
4. 探测可验证的 hooks、MCP、Shell 和进程包装能力；
5. 自动选择最高可靠的 A/B/C 接入级别；
6. 安装安全的 Adapter，或输出明确的降级路径；
7. 写入一个 `session.started` 测试事件，验证认证和事件写路径，但不会创建建筑或房间；
8. 运行 doctor 并输出 `ready`、`restart_required`、`trust_required`、`identity_required`、`manual_mcp_required` 或 `wrapped_process_required` 状态。

Codex A 级运行时（当前实测为 `codex-cli 0.171.0-alpha.13`）会安装 4 个生命周期 hooks。安装后必须新建 Codex 会话，并在宿主内审查批准这些 hooks；当前已打开的会话不会热加载新配置。"已安装"、"已信任"和"已在全新会话中实际运行"是三个不同阶段，不能用配置文件存在代替运行时验收。

如果宿主支持技能安装，可以先安装初始化技能：

```bash
/absolute/path/to/shendu skill install --agent codex
```

未知 Agent 使用 `--target-dir /path/to/agent/skills`，神都不会猜测或修改未知配置。

`connect` 仍然保留为底层凭证命令，适合需要手动管理 MCP 配置或排查问题的用户；普通使用不需要先执行它。

打开浏览器：

```text
http://127.0.0.1:8787
```

需要改用其他本机端口时：

```bash
SHENDU_URL=http://127.0.0.1:8799 ./bin/shendu init --auto
```

地址优先级固定为 `--url > SHENDU_URL > Agent 凭证中的 base_url`。

## Agent 无关接入

用户侧只需要记住一个动作：`shendu init --auto`。用户在 Codex、Hermes、DeepSeek Harness、WorkBuddy 或其他具备 Shell/Agent 能力的宿主中执行同一动作，不需要手工选择 A/B/C。`attach --auto` 仍保留为底层能力探测和安装入口。

| 级别 | 能力 | 当前实现 | 自动覆盖范围 |
|---|---|---|---|
| A | 原生生命周期 hooks | Hermes Adapter；Codex hooks Adapter（当前实测 `0.171.0-alpha.13`） | Hermes 覆盖 `session.started`、`turn.started`、`turn.completed`；Codex 覆盖全部 4 个生命周期事件 |
| B | 进程包装器 | `shendu run` | 包装进程的启动、工作轮次和结束 |
| C | MCP/CLI/REST 主动上报 | 任意具备真实主动调用能力的 Agent；旧 Codex 运行时降级到此路径 | 取决于 Agent 是否实际调用工具 |

重要边界：

- Agent 品牌名只能用于选择 Adapter，不能单独作为能力证据；
- “MCP 工具存在”不等于 Agent 会自动调用；
- “MCP 已注册”不等于已经自动监听或捕获完整会话；
- Codex hooks Adapter（当前实测 `0.171.0-alpha.13`）只自动记录生命周期和有限摘要，不会自动生成语义检查点或交接包；
- Codex 0.139 虽然曾声明 hooks stable，但普通会话未实际执行用户生命周期 hooks，因此按运行证据降级为 C；
- 没有可靠生命周期接口的 Agent 会得到 B/C 降级说明，神都不会虚假承诺完整自动捕获；
- Adapter 只负责能力探测、配置安装和事件翻译，所有事件最终进入同一个标准 Agent Event 入口。

## 三种操作方式

### CLI

适合所有具备 Shell 能力的 Agent：

```bash
./bin/shendu task list --agent codex
./bin/shendu task context <task-id> --agent codex
./bin/shendu task claim <task-id> --agent codex
./bin/shendu checkpoint <task-id> --agent codex --summary "完成第一阶段" --next "继续验收"
./bin/shendu handoff <task-id> --agent codex --goal "完成项目" --status "核心功能已实现" --next "执行验收"
```

通用 B 级接入示例：

```bash
./bin/shendu run --agent generic --name "我的 Agent 会话" -- <agent-command>
```

### Codex 生命周期 hooks

Codex A 级能力由运行时版本门槛和 `codex features list` 的 hooks 能力声明确认；安装后还必须通过 Codex 官方 app-server 的 `hooks/list` 确认神都管理的 4 个 handlers 均为 trusted，并用全新会话完成运行时验收。trusted 是运行前置条件，不是 A 级分类门槛。

当前安装的生命周期映射：

```text
SessionStart      -> session.started
UserPromptSubmit  -> turn.started
Stop              -> turn.completed
SessionEnd        -> session.ended
```

`SessionStart` 只建立 AgentSession；第一条用户 Prompt 才创建或复用 Task，并创建 Execution。hooks 会保留有限 Prompt/最终回复摘要，但不保存完整会话正文。Codex 仍需要主动调用 `checkpoint`、`decision` 和 `handoff` 来记录高信号语义状态。

### 可选 stdio MCP

stdio MCP 是主动语义上报接口，不是 Codex A 级 hooks 的替代品，也不是默认自动接入路径。需要 `task_context`、`task_checkpoint`、`task_handoff` 等工具调用的 Agent，可以额外配置：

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

当前 MCP 提供 14 个工具：

`agent_event`、`task_list`、`task_context`、`task_create`、`task_claim`、`task_checkpoint`、`task_handoff`、`task_complete`、`subtask_create`、`subtask_update`、`decision_record`、`artifact_register`、`transcript_import`、`attachment_upload`。

如果希望在 Codex 中额外启用主动工具，可手动注册：

```bash
codex mcp add shendu -- /absolute/path/to/shendu mcp --agent codex
codex mcp list
```

注册后必须新建会话，旧会话不会热加载 MCP Server。MCP 工具只有被实际调用时才写入语义事件；它不会替代 hooks，也不会自动抓取完整会话。

### REST / OpenAPI

本地 REST 基础地址：

```text
http://127.0.0.1:8787/api/v1
```

运行中的服务提供：

```text
http://127.0.0.1:8787/openapi.yaml
```

新增的 Agent 接入路由包括：

```text
POST /api/v1/agent-events
POST /api/v1/project-links
GET  /api/v1/project-links
```

Agent 写请求使用 `Authorization: Bearer <token>` 和可选的 `Idempotency-Key`。Go SDK 位于 `pkg/client` 和 `pkg/model`。

## 数据与备份

默认数据目录由 `os.UserConfigDir()` 决定，通常包含：

```text
shendu.db
attachments/
transcripts/
backups/
shendu.log
agents/
```

日常自动备份默认每 24 小时执行一次并保留 7 份；也可手动运行：

```bash
./bin/shendu workspace backup
./bin/shendu workspace restore <backup.db> --yes
./bin/shendu workspace prune --keep 7
./bin/shendu workspace export --output shendu-workspace.json
```

Workspace JSON 包含 Task、Subtask、Execution、Event、Decision、Artifact、Handoff、TaskDependency、ProjectLink、AgentSession 和 AgentEvent 的结构化数据，但不包含 Agent Token、Lease、附件二进制或转录二进制。

重要：SQLite 备份和 Workspace JSON 导出都不包含附件与转录二进制文件，必须另行备份 `attachments/` 和 `transcripts/`。

## 开发

```bash
go test ./... -count=1
go vet ./...
make build
```

Web 构建产物不提交到 Git。新克隆仓库请使用 `make build`，它会先生成前端资源，再通过 `go:embed` 嵌入 Go 二进制。

## 文档

- [产品与边界](docs/product.md)
- [Agent 接入](docs/agent-onboarding.md)
- [架构](docs/architecture.md)
- [OpenAPI](openapi.yaml)

## 许可证

许可证尚未确定。正式公开发布前需要单独确认；在许可证确定前，不应把仓库描述为已经具备完整开源授权条款。
