# 神都初始化命令与技能设计

## 目标

把“复制一段神都接入提示词给 Agent”收敛为一个可重复执行的初始化入口：

```bash
/absolute/path/to/shendu init --auto --json
```

并提供一个可安装的 `shendu-init` 技能包，让 Agent 能按统一状态机完成初始化、诊断和后续动作。

## 边界

- 技能只做编排，不承载能力探测、凭证、事件写入等业务逻辑。
- 初始化逻辑放在 CLI，便于测试、版本化和跨 Agent 复用。
- 不自动修改未知 Agent 配置。
- 不自动信任 hooks。
- 不猜测 Agent 名称或类型。
- 第一次仍需要一次 bootstrap：安装技能或执行一条初始化命令。
- 当前已运行的 Agent 会话不能热加载 hooks 或 MCP 配置。

## CLI 状态机

`shendu init --auto` 返回以下状态之一：

| 状态 | 含义 | 下一步 |
|---|---|---|
| `ready` | 接入和诊断均完成 | 无 |
| `restart_required` | 配置已安装，但当前会话不会热加载 | 新建 Agent 会话 |
| `trust_required` | hooks 已安装但未全部 trusted | 在宿主中批准 hooks |
| `identity_required` | 只识别到 generic shell，无法安全判断 Agent | 提供真实可执行入口或 MCP |
| `manual_mcp_required` | 检测到 MCP 接口，但未知宿主配置格式 | 手动注册 `shendu mcp` |
| `wrapped_process_required` | 只能使用 B 级进程包装 | 用 `shendu run` 新开会话 |

`--dry-run` 不写配置、不申请凭证、不发送真实业务事件。

## 技能包

新增 `shendu-init` 技能，内容只包含：

1. 运行 `shendu init --auto --json`；
2. 根据 `status` 执行对应动作；
3. 遇到 `identity_required` 停止并报告 detection；
4. 遇到 `restart_required` 要求新开会话；
5. 遇到 `trust_required` 要求宿主批准 hooks；
6. 遇到 `manual_mcp_required` 输出 MCP 配置；
7. 遇到 `wrapped_process_required` 输出 `shendu run` 命令；
8. 完成后运行 `shendu doctor --json`。

技能安装：

```bash
shendu skill install --agent codex
shendu skill install --target-dir /path/to/agent/skills
```

未知 Agent 必须显式提供 `--target-dir`，不得猜测配置目录。

## Web 页面

接入弹窗从长提示词改为：

```text
<shendu> init --auto
```

并说明该命令必须在目标 Agent 的 Shell 中执行；如果宿主支持技能安装，可先执行 `shendu skill install`。

## 验收

- `shendu init --auto --dry-run --json` 输出稳定状态和 detection。
- `shendu init --auto` 能复用现有 attach/doctor 写路径。
- `shendu skill install --agent codex` 写入带 managed marker 的 `SKILL.md`。
- 未带 managed marker 的目标文件不会被静默覆盖。
- Web 页面不再展示长提示词。
- Go 测试和 Web build 通过。
