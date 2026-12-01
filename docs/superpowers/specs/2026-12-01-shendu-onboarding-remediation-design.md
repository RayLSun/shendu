# 神都首次接入与 DSH 修复设计

## 状态

- 首版设计：2026-12-01
- 实现状态：代码已修，隔离验证完成
- 未完成边界：原项目增量回灌后复验、真实 Hermes/Codex/DSH 新会话、Windows 实机、发布授权

## 1. 兼容目标

保留当前 dirty worktree 的 `init`、`skill install`、onboarding API、Hermes hook 原生名称修复和 Web onboarding 实现。保留 `Level`、`Adapter`、`Capabilities`、`available/source/detail` 等旧字段；新语义通过附加字段表达，不做 breaking rename。

## 2. 五层证据模型

```text
identity -> runtime candidate -> candidate discovery -> capability probe -> runtime observation
```

- identity：显式 `--agent`/`SHENDU_AGENT` 或唯一非空品牌环境；
- runtime candidate：显式 `--executable`、PATH、App bundle、DSH 安装目录；
- candidate discovery：多个候选时保留 ambiguity，不静默替换；
- capability probe：version/help/features/hooks help 的实际执行结果；
- runtime observation：匹配 agent+adapter 的新鲜生命周期事件；能推导当前 session 时必须同时匹配 external session id，否则 `runtime_session_matched=false`。

`Evidence` 扩展：

```json
{
  "capability": "native_mcp",
  "available": false,
  "source": "command_probe",
  "detail": "...",
  "attempted": true,
  "stage": "mcp_help",
  "reason": "execution_failed",
  "candidate_source": "DSH_INSTALL_DIR"
}
```

`reason` 区分 `no_executable_candidate`、`execution_failed`、`unsupported_help`、`runtime_ambiguous`、`dry_run_deferred` 等。`available=false` 不再自动解释为“不支持”。

## 3. Codex

- 有 PATH 候选时优先保留 PATH 作为被探测对象；
- 同时发现 App bundle 且路径不同，记录 ambiguity 并禁止 A 自动安装；
- `SHENDU_CODEX_EXECUTABLE` 和 `--executable` 是显式选择；
- 显式 runtime 仍需版本、`features list`、MCP help / hooks trust 等探测；
- dry-run 跳过 codex app-server trust 探测，标为 deferred；
- Codex C 级且 `mcp_cli=true` 时，非 dry-run 使用被探测的 Codex executable 执行 MCP 注册。

## 4. Hermes

A 级门槛：

1. 找到可执行文件；
2. `hermes --version` 成功；
3. `hermes hooks --help` 成功并显示 hook 管理契约；
4. 运行时由真实新会话事件完成最终验收。

环境变量、文件存在、hook 配置存在、allowlist/trusted 和 attach-probe 都不能单独产生 ready。

## 5. DSH

- `DSH_INSTALL_DIR` 只用于发现已知 launcher 形状；
- `DSH_NODE_EXECUTABLE` 只记录 runtime 线索，绝不执行 Node 推断 harness CLI；
- 对存在的 launcher 可执行 `--version`/help 探测；
- 本机 `dsh --help` 只证实 profile/plugin launcher，不证实 MCP schema；
- 未证实 MCP 时保持 B，并给出 wrapper/CLI/REST 合法路径；文案写“unverified”，不写“unsupported”。

## 6. Init verification

`initReport.verification`：

```text
server_reachable
credential_issued
credentialed
authenticated
write_probe_ok
adapter_configured
adapter_trusted
runtime_observed
runtime_reason
mcp.help
mcp.configured
mcp.initialize
mcp.tools_list
mcp.tool_call
mcp.event_received
```

状态优先级：

```text
restart_required > trust_required > verification_required > ready
```

`ready` 需要对应 adapter 的配置/信任状态和 `runtime_observed=true`。runtime observation 只接受匹配 agent+adapter 的最近 10 分钟真实事件。

## 7. 服务

`/healthz`：

```json
{
  "ok": true,
  "service": "shendu",
  "version": "0.1.0-local",
  "protocol_version": "1",
  "local_only": true,
  "pid": 1234
}
```

诊断：

- 错误服务：`service_identity_mismatch`；
- 旧服务缺 protocol：`legacy_incompatible`；
- 协议不同：`protocol_incompatible`；
- 非 local-only：`local_only_violation`；
- 端口被未知服务占用：`port_conflict`；
- 启动进程 bind 失败：`bind_failed`。

自动启动写入 `0600 service.json`：PID、executable、base URL、DB、version、started_at、ownership token。stop/restart 使用 ownership token + health PID 校验，不 kill 任意 PID。

## 8. Web / CLI / 文档

- 用户入口 `shendu init --auto`；
- `attach` 兼容；
- Web 默认只展示 init，不再无条件展示 Codex skill；
- 技能安装必须根据 `detection.agent_name` 或显式 target-dir；
- A/B/C 保留，另报告 `transport_modes: hooks|wrapper|mcp|manual`；
- wrapper 只承诺 process-level turn。

## 9. 打包与发布边界

- `make package` 生成 macOS/Linux/Windows release-shaped artifact + checksums；
- `make smoke` 在临时 HOME 验证 version/help/init-help/dry-run/health/嵌入 Web；
- release workflow 仅手动上传 artifact；
- 本地交叉编译不等于实机验证，包存在不等于公开发布。
