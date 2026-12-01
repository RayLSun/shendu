import { useCallback, useEffect, useMemo, useState } from 'react'
import { getOnboardingInfo } from '../lib/api'
import type { OnboardingInfo } from '../types'

interface OnboardingModalProps {
  onClose: () => void
  onCopy: (text: string, label: string) => void
}

export default function OnboardingModal({ onClose, onCopy }: OnboardingModalProps) {
  const [info, setInfo] = useState<OnboardingInfo>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const loadInfo = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      setInfo(await getOnboardingInfo())
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法读取本机神都 CLI 路径')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadInfo()
  }, [loadInfo])

  const commandBlock = useMemo(
    () => info ? `${info.command} init --auto` : '',
    [info],
  )

  return (
    <div className="modal-backdrop" role="presentation" onMouseDown={onClose}>
      <div className="modal-card onboarding-modal" role="dialog" aria-modal="true" aria-labelledby="onboarding-title" onMouseDown={(event) => event.stopPropagation()}>
        <div className="modal-heading">
          <div>
            <span className="eyebrow">AGENT ONBOARDING</span>
            <h2 id="onboarding-title">一条命令接入神都</h2>
          </div>
          <button className="icon-button" onClick={onClose} aria-label="关闭">×</button>
        </div>
        <p className="modal-intro">在目标 Agent 自己的 Shell/终端中执行。神都会根据当前运行环境自动识别 Agent，不需要手工填写名称或类型。</p>
        {loading && <p className="onboarding-state">正在读取本机神都 CLI 路径…</p>}
        {error && (
          <div className="onboarding-state is-error" role="alert">
            <p>{error}</p>
            <button className="secondary-button" onClick={() => void loadInfo()}>重新读取</button>
          </div>
        )}
        {commandBlock && <pre className="prompt-preview">{commandBlock}</pre>}
        <p className="modal-intro">先运行初始化命令并查看 `detection.agent_name`、`detection.kind` 和 next actions。技能安装是可选项：只有宿主与目标目录已经确认时，才使用 `skill install --agent &lt;detected&gt;`；未知宿主请显式传 `--target-dir`，不要套用其他 Agent 的命令。</p>
        <div className="modal-actions">
          <button className="secondary-button" onClick={onClose}>稍后接入</button>
          <button className="primary-button" disabled={!commandBlock} onClick={() => onCopy(commandBlock, '神都初始化命令')}>复制初始化命令</button>
        </div>
      </div>
    </div>
  )
}
