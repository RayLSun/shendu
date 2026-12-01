# 神都产品说明

## 1. 一句话定义

神都是一个 Agent 无关的持久任务城邦：把持续性项目变成大楼，把子任务变成楼层，把 Agent 的每次执行变成房间。

神都不运行 Agent，也不自动抓取 Agent 的完整会话。它保存任务的结构化状态、执行检查点和交接包，让不同 Agent 可以在离开后由另一个 Agent 接续工作。

## 2. 第一版要解决的问题

使用多个 Agent 工作时，任务状态通常散落在不同会话、机器和工具中。更换 Agent 后，下一位执行者往往需要重新理解：

- 项目目标是什么；
- 已经完成了什么；
- 哪些尝试失败过；
- 为什么做出当前技术选择；
- 文件和入口在哪里；
- 下一步应该做什么；
- 当前是否有阻塞或风险。

第一版只聚焦三件事：

1. **任务记录**：保存项目、楼层、执行、事件、决策、产物、附件和交接；
2. **跨 Agent 交接**：新 Agent 通过结构化上下文继续已有工作；
3. **城市展示**：由任务语义自动生成可旋转、可缩放的等距沙盘。

## 3. 产品边界

### 本地开源版 `shendu-core`

- 单用户、无账号系统；
- SQLite 本地存储；
- Go 单二进制服务，内嵌 React Web UI；
- 只监听 `127.0.0.1` 或其他 loopback 地址；
- 同机 Agent 通过生命周期 hooks、CLI、本地 REST 或 stdio MCP 接入；
- 提供 OpenAPI 和 Go SDK；
- 不提供 VPS、公网域名、反向代理或远程自托管能力；
- 不执行 Agent、不管理模型 API Key、不调度任务；
- 支持显式 Workspace JSON 导出和导入；
- 支持本地附件、转录文件和 SQLite 备份。

### 未来云端版 `shendu-cloud`

- 使用 PostgreSQL 和账号体系；
- 一个账号可在 macOS、Windows、Linux 多台设备访问同一 Workspace；
- 云端是唯一事实源；
- 计划入口为 `https://shendu.aibuy168.cn`；
- 不纳入当前仓库的本地版实现。

本地版与云端版未来只通过显式导出/导入迁移，不提供自动双向同步。

## 4. 核心领域语义

| 产品概念 | 领域对象 | 含义 |
|---|---|---|
| 大楼 | Task | 一个持续性的项目或工作流 |
| 楼层 | Subtask | 项目中的一个子任务 |
| 房间/施工记录 | Execution | 某个 Agent 的一次执行或会话 |
| 施工日志 | Event | 追加写入的状态变化和关键动作 |
| 档案 | Decision | 已记录的关键决策及原因 |
| 资料引用 | Artifact | 文件、URL、附件或转录等产物索引 |
| 交班记录 | Handoff | 给下一位 Agent 的高信号上下文快照 |
| 城邦 | Workspace | 当前本地版本中的单用户数据边界 |
| 道路 | TaskDependency | 任务之间的语义依赖 |

建筑原型、城区颜色和楼层数量只影响展示，不改变任务事实。

## 5. 标准工作流

1. 用户在目标 Agent 中执行一次 `shendu init --auto`，由神都探测可验证能力并自动选择 A/B/C 接入；
2. 用户或 Agent 创建 Task，或由首次实质 Agent Event 按项目锚点自动创建或复用 Task；
3. Agent 运行 `shendu task list --agent <name>` 查找未完工大楼；
4. Agent 读取 `task context`，获取 Brief、Subtask、最新 Handoff、事件、决策、产物和租约；
5. Agent 调用 `task claim` 获得默认 30 分钟的写租约；
6. Agent 在神都之外完成工作；
7. Agent 在关键阶段写 `checkpoint`，必要时发送 `heartbeat`；
8. Agent 按需写 `decision`、登记 `artifact`、上传附件或显式导入会话转录；
9. Agent 调用 `handoff` 写入已完成、未完成、失败尝试、风险和下一步，同时释放租约；
10. 未完成时，下一位 Agent 领取同一任务并继续；
11. 任务完成时，执行者在 `handoff` 释放租约后再次 `claim`，再调用 `complete` 结束任务；
12. Web 优先通过 SSE 接收刷新信号，并在 250ms 防抖后重新拉取数据；SSE 不可用时由 10 秒轮询兜底。

## 6. 可靠性原则

- **主动写入关键事实**：Agent 负责在关键节点写 checkpoint、decision 和 handoff，神都不读取聊天窗口；
- **有限自动记录**：已验证的生命周期 hooks 可以自动记录 session/turn 事件和有限摘要，但不能替代 Agent 主动提交语义状态；
- **统一入口**：用户只执行 `shendu init --auto`，接入级别由可验证的 hooks、MCP、Shell 和进程包装能力决定，不由品牌名推断；
- **诚实降级**：MCP 工具存在不等于 Agent 会自动调用，MCP 注册成功也不等于神都自动监听或捕获完整会话；
- **追加历史**：关键写操作产生 Event，不静默覆盖历史；
- **幂等重试**：支持 `Idempotency-Key`，相同请求重放不会重复创建业务结果；
- **短期租约**：同一任务默认只有一个有效写租约，租约过期后可被其他 Agent 接管；
- **交接优先**：正常结束会话前应提交 Handoff；
- **Workspace 隔离**：Agent Token 绑定 Workspace，不能跨 Workspace 使用；
- **导入不迁移凭证**：导出包不包含 Token 和 Lease，导入后必须重新 `connect`。

## 7. 城市展示原则

- 城市沙盘是语义数据的投影，不是任务事实源；
- 建筑由 Task 数据自动生成，不手工写入坐标；
- 中央宫殿表示 Owner 居所；
- 宫殿外围保留至少两栋大楼宽度的净空；
- 新任务只寻找新地块，不移动已有建筑；
- 首版提供六类建筑原型和五类城区色彩；
- 状态使用独立灯光、符号和标签表达，不与城区色混淆；
- Task 依赖关系在城中生成道路；
- Web 支持搜索、城区筛选、状态筛选和完整建筑档案。

## 8. 当前可用能力

- 默认 Workspace 与 `神都 v1.0` 种子任务；
- 统一 Agent 接入 `init --auto`、底层安装 `attach --auto`、能力诊断 `doctor` 和 B 级进程包装器 `shendu run`；
- 标准 Agent Event、幂等事件写入、ProjectLink 和 AgentSession；
- Hermes hooks Adapter（版本与 hooks 管理契约验证通过才判 A）；Codex hooks Adapter（当前实测 `0.171.0-alpha.13`；精确兼容门槛以代码为准）；未通过已验证当前 runtime 门槛或存在多 runtime ambiguity 的 Codex 降级为 C；Generic/DeepSeek/WorkBuddy 默认 B 级包装路径；DSH 当前仅证实 launcher，MCP/hooks 待真实宿主验收；
- Task 创建和查询；
- Agent connect 与 Token 哈希存储；
- Claim、Heartbeat、Checkpoint、Handoff、Release、Complete；
- Subtask 创建与更新；
- Decision 和 Artifact 记录；
- 附件上传与下载；
- JSON/JSONL 会话转录显式导入；
- Task 依赖与城市道路；
- 租约冲突、过期接管和幂等重放；
- Workspace 导出/导入；
- SQLite 自动/手动备份、恢复和清理；
- SSE 实时刷新与轮询兜底；
- CLI、REST、stdio MCP、OpenAPI、Go SDK 和 Web UI。

## 9. 明确不在本地第一版内

- 用户注册、登录和多用户账号；
- PostgreSQL 云端服务；
- 多设备同步；
- VPS、公网域名和远程访问；
- 自动捕获完整 Agent 会话；
- 日志导入和自动会话导入；
- 自动启动或调度 Agent；
- 细粒度权限 scopes 管理界面和 Token 撤销 UI。

## 10. 成功标准

第一版应能证明：

- 更换 Agent 后，新 Agent 可以仅依据神都上下文继续任务；
- 用户可以在城市中快速识别施工中、受阻和已完成项目；
- 任务数据可以导出，并在另一个本地实例恢复；
- 新增任务不会破坏已有城市布局；
- 本地服务不会意外暴露到公网。
