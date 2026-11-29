# 神都（ShenDu）

神都是一个 Agent 无关的持久任务城邦：把持续性项目变成大楼，把子任务变成楼层，把 Agent 的每次执行变成房间。

第一版专注三件事：

- 任务记录；
- 跨 Agent 交接；
- 由语义数据自动生成的 3D 城市展示。

## 当前实现状态

这是本地版 `shendu-core` 的第一个垂直切片：

- Go 单二进制本地服务；
- SQLite 本地存储；
- 默认 Workspace；
- `神都 v1.0` 种子任务、楼层和执行记录；
- REST API；
- 本机 Agent CLI 接入；
- 任务领取、检查点和交接包；
- Workspace JSON 导出/导入；
- React + React Three Fiber 城市沙盘。

本地版只监听 `127.0.0.1`，不提供 VPS、公网域名或远程自托管部署能力。跨机器访问属于未来的 `shendu-cloud` 版本，不属于本仓库的本地版边界。

## 快速开始

要求：Go 1.24+、Node.js 22+、pnpm。

```bash
make build
./bin/shendu connect --agent codex --kind codex
```

`connect` 会自动创建首次运行所需的配置目录、启动仅监听 loopback 的本地服务、创建 Agent 凭证，并输出一段可直接交给 Agent 的接入提示词。提示词会使用当前运行二进制的绝对路径，不要求 `shendu` 已经在 `PATH` 中。随后浏览器打开 <http://127.0.0.1:8787>。

需要改用其他本机端口时：

```bash
SHENDU_URL=http://127.0.0.1:8799 ./bin/shendu connect --agent codex --kind codex
```

地址优先级固定为 `--url > SHENDU_URL > Agent 凭证中的 base_url`。

如果希望手动管理服务：

```bash
./bin/shendu serve
./bin/shendu connect --agent codex --kind codex --no-start
```

之后可以使用：

```bash
./bin/shendu task list --agent codex
./bin/shendu task context <task-id> --agent codex
./bin/shendu task claim <task-id> --agent codex
./bin/shendu checkpoint <task-id> --agent codex --summary "完成第一阶段" --next "继续实现 API"
./bin/shendu handoff <task-id> --agent codex --goal "完成任务" --status "第一阶段完成" --next "继续实现 API"
```

## 开发

```bash
go test ./...
cd web && pnpm install --frozen-lockfile && pnpm build
cd .. && go build -trimpath -o bin/shendu ./cmd/shendu
```

Web 构建产物不提交到 Git。新克隆仓库请使用 `make build`，它会先生成前端资源，再通过 `go:embed` 嵌入 Go 二进制。

当前接入方式为 CLI + 本地 REST。MCP、OpenAPI、附件上传和自动备份尚未实现，详见 [Agent 接入](docs/agent-onboarding.md)。

## 文档

- [产品与边界](docs/product.md)
- [Agent 接入](docs/agent-onboarding.md)
- [架构](docs/architecture.md)

## 许可证

许可证尚未确定，正式公开仓库前需要单独确认。
