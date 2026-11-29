import { useState, type FormEvent } from 'react'
import { createTask } from '../lib/api'
import { DISTRICTS } from '../lib/city'
import type { District } from '../types'

interface CreateTaskModalProps {
  onClose: () => void
  onCreated: (title: string) => void
}

export default function CreateTaskModal({ onClose, onCreated }: CreateTaskModalProps) {
  const [title, setTitle] = useState('')
  const [summary, setSummary] = useState('')
  const [district, setDistrict] = useState<District>('technology')
  const [scale, setScale] = useState('standard')
  const [priority, setPriority] = useState('medium')
  const [subtasks, setSubtasks] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!title.trim()) return
    setBusy(true)
    setError('')
    try {
      await createTask({
        title: title.trim(),
        summary: summary.trim(),
        district,
        scale,
        priority,
        subtasks: subtasks.split('\n').map((item) => item.trim()).filter(Boolean),
      })
      onCreated(title.trim())
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '创建失败')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="modal-backdrop" role="presentation" onMouseDown={onClose}>
      <form className="modal-card create-modal" onSubmit={submit} onMouseDown={(event) => event.stopPropagation()}>
        <div className="modal-heading">
          <div>
            <span className="eyebrow">NEW CONSTRUCTION</span>
            <h2>为新城建奠基</h2>
          </div>
          <button type="button" className="icon-button" onClick={onClose} aria-label="关闭">×</button>
        </div>
        <label className="field-label">
          <span>大楼名称</span>
          <input autoFocus value={title} onChange={(event) => setTitle(event.target.value)} placeholder="例如：内容增长引擎" required />
        </label>
        <label className="field-label">
          <span>项目摘要</span>
          <textarea value={summary} onChange={(event) => setSummary(event.target.value)} rows={3} placeholder="这栋大楼长期要完成什么？" />
        </label>
        <div className="form-grid">
          <label className="field-label">
            <span>所属城区</span>
            <select value={district} onChange={(event) => setDistrict(event.target.value as District)}>
              {Object.entries(DISTRICTS).map(([key, value]) => <option key={key} value={key}>{value.name}</option>)}
            </select>
          </label>
          <label className="field-label">
            <span>建筑规模</span>
            <select value={scale} onChange={(event) => setScale(event.target.value)}>
              <option value="small">小型</option>
              <option value="standard">标准</option>
              <option value="large">大型</option>
              <option value="landmark">地标</option>
            </select>
          </label>
          <label className="field-label">
            <span>优先级</span>
            <select value={priority} onChange={(event) => setPriority(event.target.value)}>
              <option value="low">低</option>
              <option value="medium">中</option>
              <option value="high">高</option>
              <option value="critical">关键</option>
            </select>
          </label>
        </div>
        <label className="field-label">
          <span>初始楼层（每行一个子任务）</span>
          <textarea value={subtasks} onChange={(event) => setSubtasks(event.target.value)} rows={4} placeholder={'定义目标\n完成第一版\n验收发布'} />
        </label>
        {error && <div className="inline-error">{error}</div>}
        <div className="modal-actions">
          <button type="button" className="secondary-button" onClick={onClose}>取消</button>
          <button type="submit" className="primary-button" disabled={busy || !title.trim()}>{busy ? '正在奠基…' : '建立大楼'}</button>
        </div>
      </form>
    </div>
  )
}
