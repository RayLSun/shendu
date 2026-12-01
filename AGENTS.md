# AGENTS.md — 神都 bootstrap

本文件只提供最短启动路径；已有更具体指令优先。

1. 先读 `README.md` 和 `docs/agent-onboarding.md`。
2. 构建：`make build`。不要只跑 `go build`，Web 资源需要先由 `pnpm build` 生成并嵌入。
3. 在目标 Agent 自己的 Shell 中先执行：
   `./bin/shendu init --auto --dry-run --json`
4. 非 dry-run 初始化：`./bin/shendu init --auto`。按 `status`、`detection.identity_status`、`verification` 和 `next_actions` 处理，不要按品牌名猜测能力。
5. `ready` 必须同时具备对应 adapter 的配置/信任状态和新鲜的 `runtime_observed` 事件；“配置已存在”或 attach-probe 不等于真实 hooks 工作。
6. 不修改未知 Agent 配置，不自动信任 hooks，不输出 token，不把真实宿主配置写入仓库。
7. 修改代码后至少运行：`gofmt`、`make build`、`go test ./... -count=1`、`go test -race ./... -count=1`、`go vet ./...`、`make matrix`、`cd web && pnpm build`、`cmp openapi.yaml internal/api/openapi.yaml`、`git diff --check`。
8. 发布、真实宿主验收和公开包分发不是本地代码修复的自动结果；没有明确授权不要触发 release workflow 或发布。
