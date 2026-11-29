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
- 13 个 MCP 工具；
- Task、Subtask、Execution、Event、Decision、Artifact、Attachment 和 Handoff；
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
./bin/shendu connect --agent codex --kind codex
```

`connect` 会：

1. 检查本地服务；
2. 首次运行时自动创建配置目录并启动 loopback 服务；
3. 创建 Agent 凭证；
4. 输出一段可直接交给 Agent 的接入提示词。

提示词使用当前二进制的绝对路径，不要求 `shendu` 已经在 `PATH` 中。随后浏览器打开 <http://127.0.0.1:8787>。

需要改用其他本机端口时：

```bash
SHENDU_URL=http://127.0.0.1:8799 ./bin/shendu connect --agent codex --kind codex
```

地址优先级固定为 `--url > SHENDU_URL > Agent 凭证中的 base_url`。

## 三种接入方式

### CLI

适合所有具备 Shell 能力的 Agent：

```bash
./bin/shendu task list --agent codex
./bin/shendu task context <task-id> --agent codex
./bin/shendu task claim <task-id> --agent codex
./bin/shendu checkpoint <task-id> --agent codex --summary "完成第一阶段" --next "继续验收"
./bin/shendu handoff <task-id> --agent codex --goal "完成项目" --status "核心功能已实现" --next "执行验收"
```

### stdio MCP

适合原生支持 MCP 的 Agent。先为对应 Agent 执行一次：

```bash
./bin/shendu connect --agent codex --kind codex
```

随后在 MCP 客户端中配置：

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

MCP 提供 13 个工具：

`task_list`、`task_context`、`task_create`、`task_claim`、`task_checkpoint`、`task_handoff`、`task_complete`、`subtask_create`、`subtask_update`、`decision_record`、`artifact_register`、`transcript_import`、`attachment_upload`。

### REST / OpenAPI

本地 REST 基础地址：

```text
http://127.0.0.1:8787/api/v1
```

运行中的服务提供：

```text
http://127.0.0.1:8787/openapi.yaml
```

Go SDK 位于 `pkg/client` 和 `pkg/model`。

## 开发

```bash
go test ./... -count=1
go vet ./...
cd web && pnpm install --frozen-lockfile && pnpm build
cd .. && go build -trimpath -o bin/shendu ./cmd/shendu
```

Web 构建产物不提交到 Git。新克隆仓库请使用 `make build`，它会先生成前端资源，再通过 `go:embed` 嵌入 Go 二进制。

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

重要：SQLite 备份和 Workspace JSON 导出都不包含附件与转录二进制文件，必须另行备份 `attachments/` 和 `transcripts/`。

## 文档

- [产品与边界](docs/product.md)
- [Agent 接入](docs/agent-onboarding.md)
- [架构](docs/architecture.md)
- [OpenAPI](openapi.yaml)

## 许可证

许可证尚未确定。正式公开发布前需要单独确认；在许可证确定前，不应把仓库描述为已经具备完整开源授权条款。
