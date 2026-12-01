# 神都首次接入与 DSH 修复交付报告

## 状态

- 报告日期：2026-12-01
- 验证环境：独立 linked worktree + 临时 HOME/配置/数据库/loopback 端口
- 原项目：保留用户原有 dirty worktree，本轮只应用经过基线哈希校验的增量
- 原始基线：HEAD `979311d5c962c3cd9332fe65659f5b22628ccbb3` + 27 modified + 7 untracked
- 基线快照与长日志：仓库外本机验证 artifact，不纳入提交
- 当前阶段：隔离实现与验证完成；已安全增量应用到原项目并完成复验

## 发现处理状态

| 编号 | 状态 | 实现/证据 |
|---|---|---|
| C-01 | 代码已修，待发布 | 统一 init；release-shaped 打包、clean-home CI smoke；未创建公开 release |
| C-02 | 代码已修 | Codex 多 runtime ambiguity；显式 executable；隔离矩阵验证旧 PATH+新 App 不装 A |
| H-01 | 代码已修 | Codex MCP 注册接线；dry-run 预览；绝对路径；MCP 六阶段 verification |
| H-02 | 代码已修 | 重复 init 不再 ready；runtime observation API + freshness + adapter/agent/session 匹配 |
| H-03 | 代码已修 | health service/local_only/protocol/pid；wrong 200/legacy/protocol/port conflict 测试 |
| H-04 | 代码已修 | dry-run 跳过 app-server trust probe，证据标 deferred；无宿主/神都写入测试 |
| H-05 | 代码已修 | 空值忽略、多品牌 ambiguity、显式 generic 保持 B wrapper |
| H-06 | 代码已修 | Hermes 版本+hooks 管理 help 契约；当前失败环境不误报 A |
| H-07 | 代码已修，待发布/实机 | 三平台 artifact、checksums、install、smoke、release workflow（未触发） |
| H-08 | 代码与 Wiki 已修 | init 唯一用户入口，attach 兼容；README/Web/Wiki 同步 |
| M-01 | 代码已修 | Web 不再无条件展示 Codex skill |
| M-02 | 代码已修 | service status/start/stop/restart；token+PID ownership；不 kill 任意 PID |
| M-03 | 已补测试 | 新增隔离 onboarding matrix 与 RED/GREEN 单测 |
| M-04 | 代码已修 | CompleteTask lease/execution/RowsAffected 错误传播和回滚 |
| DSH BUG-1～7 | 代码已修或明确待真实验收 | 五层证据、B/C 合法路径、dry-run、health、MCP 阶段；真实 DSH MCP/hooks 未执行 |

## 契约核验

- DSH bundle launcher：本机只读检查到的已安装 launcher（未把本机绝对路径纳入代码依赖）
  - `--version`：`0.2.2-rc.5`
  - `--help`：profile/plugin launcher；未证明 MCP；未执行猜测的 MCP schema
- 本机 Codex PATH：`codex-cli 0.139.0`
  - `codex mcp --help`：展示 add/remove/list/get
- 本机 Hermes `--version`：因 `hermes pm repair` 环境问题失败；因此当前环境不判 A

## 验证记录

隔离 worktree 与原项目均执行以下验证，退出码全部为 0：

| 验证 | 隔离 worktree | 原项目复验 |
|---|---:|---:|
| `gofmt` 无输出 | 0 | 0 |
| `make build` | 0 | 0 |
| `go test ./... -count=1` | 0 | 0 |
| `go test -race ./... -count=1` | 0 | 0 |
| `go vet ./...` | 0 | 0 |
| `cd web && pnpm build` | 0 | 0 |
| `cmp openapi.yaml internal/api/openapi.yaml` | 0 | 0 |
| `git diff --check` | 0 | 0 |
| clean-home smoke | 0 | 已在隔离 worktree执行 |
| `scripts/onboarding-matrix.py` | 0（10/10） | 0（10/10） |
| `make package` | 0 | 已在隔离 worktree执行 |
| `scripts/install.sh` 临时安装 + `version` | 0 | 已在隔离 worktree执行 |

长日志和原始命令输出保留在仓库外本机验证 artifact 中，未提交；版本内只记录命令、退出码和验证边界。

隔离 onboarding matrix 已覆盖：clean HOME dry-run、错误服务 200、legacy health、未知端口所有者、generic valid MCP、Codex PATH+App ambiguity、explicit Codex runtime + deferred trust、DSH install-dir launcher/MCP execution_failed、Hermes 首次 restart、重复 verification、真实 hook 路径后 ready、owned service status/stop。

打包结果位于隔离 worktree `dist/`，包含 6 个 macOS/Linux/Windows amd64/arm64 artifact、`checksums.txt` 和 `public_release=false` 的 `VERSION.txt`。本机实际运行验证了 darwin/arm64 安装包；其他平台仅 build-only。

## 原项目集成

已完成。应用前逐文件重新校验原项目当前内容仍等于 dirty baseline；结果为 0 冲突。只应用了 39 个相对快照变化的文件：25 个已有文件内容更新、14 个新文件；没有把 .git、真实配置、数据库、缓存、node_modules 或生成产物算入增量。未执行删除、checkout、reset、stash、commit、push、PR、release 或真实服务操作。

应用后原项目保持 dirty 状态；本轮没有把原项目 `main` 清理为 clean，也没有停止、重启或修改任何既有服务进程。

增量文件清单、冲突检查结果和回滚载荷仅保存在仓库外本机验证 artifact 中，不纳入提交。

## 提交与推送

- 修复分支：`Ray-L-Sun/shendu-onboarding-fixes`
- Branch URL: https://github.com/RayLSun/shendu/tree/Ray-L-Sun/shendu-onboarding-fixes
- Groundwork commit：`f5d0c2db9156e00c27e87ae0705152cf2db84f73`，https://github.com/RayLSun/shendu/commit/f5d0c2db9156e00c27e87ae0705152cf2db84f73
- Remediation commit：`33f1c0e4424d8d0f39df99938035fa1eaec0c05a`，https://github.com/RayLSun/shendu/commit/33f1c0e4424d8d0f39df99938035fa1eaec0c05a
- 原项目 `main` 仍保留用户原有 dirty 状态；远端 `main` 未合并本分支。

## 未完成/未验证边界

- 未在真实 Hermes 新会话、真实 Codex 新会话或真实 DSH 会话中做端到端验收；当前仅有隔离 fake/临时服务和本机只读契约检查。
- 未在真实 Windows 实机运行安装脚本和 service smoke；交叉编译成功不等于实机验证。
- 未创建 PR、未 merge 到 `main`、未触发 release workflow、未发布公开包、未部署。
- 未修改真实 CODEX_HOME/HERMES/DSH 配置、token、数据库、shell profile、全局安装或既有后台服务。

## 回滚

- tracked 修改文件可从本机 baseline snapshot 恢复；
- untracked 基线源码保存在同一本机 snapshot；
- 新增文件按本机 ignored 增量清单删除；
- 不执行 `git checkout/reset/stash`，不删除用户未跟踪文件。
