# 神都初始化命令与技能实施计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task.

**Goal:** 增加 `shendu init`、`shendu skill install` 和 `shendu-init` 技能包，并把 Web 接入提示词收敛为一条初始化命令。

**Architecture:** `init` 复用现有 attach/doctor 能力并输出统一状态机；技能只负责按状态编排；技能安装器只写 managed 文件，未知 Agent 必须显式指定目录。

**Tech Stack:** Go 1.24、React 19、Vite、TypeScript。

**Spec:** `docs/superpowers/specs/2026-11-30-shendu-init-skill-design.md`

## Global Constraints

- 不自动修改未知 Agent 配置。
- 不自动信任 hooks。
- 不猜测 Agent 名称或类型。
- 当前已运行会话不能热加载 hooks 或 MCP 配置。
- `--dry-run` 零配置写入、零凭证申请、零真实业务事件。

### Task 1: 初始化状态机与 CLI

**Files:**
- Modify: `internal/cli/agent.go`
- Modify: `internal/cli/cli.go`
- Test: `internal/cli/cli_test.go`

- [x] 写 `init` dry-run 测试，验证 generic 返回 `identity_required`。
- [x] 运行测试确认失败。
- [x] 提取 attach 报告构建函数，新增 `runInit` 和状态机。
- [x] 运行测试确认通过。

### Task 2: 技能安装器

**Files:**
- Create: `internal/skill/skill.go`
- Create: `internal/skill/skill_test.go`
- Create: `internal/skill/assets/shendu-init/SKILL.md`
- Modify: `internal/cli/cli.go`
- Modify: `internal/cli/agent.go`

- [x] 写技能渲染、Codex 路径、未知 Agent 拒绝、managed 文件覆盖测试。
- [x] 运行测试确认失败。
- [x] 实现技能安装器和 `shendu skill install`。
- [x] 运行测试确认通过。

### Task 3: Web 接入弹窗

**Files:**
- Modify: `web/src/components/OnboardingModal.tsx`
- Modify: `web/src/styles.css` if needed

- [x] 把长提示词替换为 `init --auto` 命令和技能安装说明。
- [x] 运行 `pnpm build` 确认通过。

### Task 4: 文档与完整验证

**Files:**
- Modify: `README.md`
- Modify: `docs/agent-onboarding.md`

- [x] 增加 `init` 和 `skill install` 文档。
- [x] 运行 `go test ./...`。
- [x] 运行 `pnpm build`。
- [x] 运行 `git diff --check`。
