import { useMemo, useState } from 'react'

interface OnboardingModalProps {
  onClose: () => void
  onCopy: (text: string, label: string) => void
}

export default function OnboardingModal({ onClose, onCopy }: OnboardingModalProps) {
  const [agent, setAgent] = useState('codex')
  const safeAgent = agent.trim().replace(/[^a-zA-Z0-9_-]/g, '') || 'codex'
  const prompt = useMemo(
    () => `你现在接入本机的“神都”任务城邦。神都是独立于你的持久任务账本，不要只把进度留在当前会话里。

第一步，在终端执行：
shendu connect --agent ${safeAgent} --kind ${safeAgent}

这会自动启动本机神都服务，并把 Agent 凭证安全保存到当前用户配置目录。凭证不要打印到聊天或写入项目文件。

第二步，查看并选择一个未完工的大楼：
shendu task list --agent ${safeAgent}

第三步，读取目标大楼的完整交接上下文：
shendu task context <task-id> --agent ${safeAgent}

第四步，正式施工前领取建造权：
shendu task claim <task-id> --agent ${safeAgent}

施工过程中，每个关键阶段主动写入检查点：
shendu checkpoint <task-id> --agent ${safeAgent} --summary "本次完成了什么" --next "下一步做什么"

结束、被阻塞或准备交给其他 Agent 时，必须提交交接包：
shendu handoff <task-id> --agent ${safeAgent} --goal "任务目标" --status "当前状态" --completed "已完成 A,已完成 B" --next "下一步 A,下一步 B" --blockers "阻塞项"

规则：
1. 神都不会抓取你的聊天记录，所有可靠状态必须由你主动写入。
2. 开始工作前先 claim，避免与另一个 Agent 同时施工。
3. 不要把密钥、Token 或完整隐私数据写入任务描述。
4. 交接包要写清已完成、正在做、失败尝试、下一步、关键文件和风险。
5. 如果 shendu 命令不存在，先提示用户当前机器尚未安装神都 CLI。`,
    [safeAgent],
  )

  return (
    <div className="modal-backdrop" role="presentation" onMouseDown={onClose}>
      <div className="modal-card onboarding-modal" role="dialog" aria-modal="true" aria-labelledby="onboarding-title" onMouseDown={(event) => event.stopPropagation()}>
        <div className="modal-heading">
          <div>
            <span className="eyebrow">AGENT ONBOARDING</span>
            <h2 id="onboarding-title">把这段提示词交给施工 Agent</h2>
          </div>
          <button className="icon-button" onClick={onClose} aria-label="关闭">×</button>
        </div>
        <p className="modal-intro">用户只需粘贴一次。Agent 会自行连接本机神都、读取交接包并在关键节点主动写入状态。</p>
        <label className="field-label">
          <span>Agent 名称</span>
          <input value={agent} onChange={(event) => setAgent(event.target.value)} placeholder="codex / hermes / deepseek / workbuddy" />
        </label>
        <pre className="prompt-preview">{prompt}</pre>
        <div className="modal-actions">
          <button className="secondary-button" onClick={onClose}>稍后接入</button>
          <button className="primary-button" onClick={() => onCopy(prompt, 'Agent 接入提示词')}>复制完整提示词</button>
        </div>
      </div>
    </div>
  )
}
