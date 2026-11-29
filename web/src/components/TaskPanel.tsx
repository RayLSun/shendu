import { useEffect, useMemo, useState } from 'react'
import { getTaskContext } from '../lib/api'
import { formatDate, eventName, STATUS, DISTRICTS } from '../lib/city'
import type { CityBuilding, TaskContext } from '../types'

interface TaskPanelProps {
  building: CityBuilding
  onClose: () => void
  onCopy: (text: string, label: string) => void
}

function ListBlock({ title, items, tone }: { title: string; items: string[]; tone?: string }) {
  if (!items.length) return null
  return (
    <section className="detail-block">
      <h4>{title}</h4>
      <ul className={`detail-list ${tone ? `detail-list--${tone}` : ''}`}>
        {items.map((item, index) => (
          <li key={`${item}-${index}`}>{item}</li>
        ))}
      </ul>
    </section>
  )
}

export default function TaskPanel({ building, onClose, onCopy }: TaskPanelProps) {
  const [context, setContext] = useState<TaskContext>()
  const [error, setError] = useState('')
  const status = STATUS[building.status] ?? STATUS.planned
  const district = DISTRICTS[building.district] ?? DISTRICTS.technology

  useEffect(() => {
    let cancelled = false
    setContext(undefined)
    setError('')
    getTaskContext(building.id)
      .then((value) => {
        if (!cancelled) setContext(value)
      })
      .catch((reason: Error) => {
        if (!cancelled) setError(reason.message)
      })
    return () => {
      cancelled = true
    }
  }, [building.id])

  const handoff = context?.latest_handoff
  const handoffText = useMemo(() => {
    if (!context) return ''
    const task = context.task
    const latest = context.latest_handoff
    return [
      `继续神都任务：${task.title}`,
      `任务 ID：${task.id}`,
      `目标：${latest?.goal || task.summary || '按任务说明继续推进'}`,
      `当前状态：${latest?.status_summary || task.status}`,
      latest?.completed?.length ? `已完成：\n- ${latest.completed.join('\n- ')}` : '',
      latest?.next_actions?.length ? `下一步：\n- ${latest.next_actions.join('\n- ')}` : '',
      latest?.blockers?.length ? `阻塞：\n- ${latest.blockers.join('\n- ')}` : '',
      latest?.important_files?.length ? `关键文件：\n- ${latest.important_files.join('\n- ')}` : '',
      `请先运行 shendu task context ${task.id} --agent <agent-name>，再 claim 后继续施工。`,
      `将 <agent-name> 替换为本机已通过 shendu connect 注册的名称。`,
    ]
      .filter(Boolean)
      .join('\n\n')
  }, [context])

  return (
    <aside className="task-panel" aria-label={`${building.title} 任务详情`}>
      <div className="task-panel__top">
        <div className="eyebrow">
          <span style={{ color: district.color }}>{district.name}</span>
          <span>大楼档案</span>
        </div>
        <button className="icon-button" onClick={onClose} aria-label="关闭任务详情">×</button>
      </div>

      <div className="task-panel__hero">
        <div className="task-sigil" style={{ '--accent': district.color } as React.CSSProperties}>
          <span>{status.symbol}</span>
        </div>
        <div>
          <h2>{building.title}</h2>
          <div className="status-line" style={{ color: status.color }}>
            <span>{status.symbol}</span> {status.name}
            <span className="status-line__divider">/</span>
            {building.progress}% 完成
          </div>
        </div>
      </div>

      <div className="progress-track" aria-label={`施工进度 ${building.progress}%`}>
        <span style={{ width: `${building.progress}%`, background: status.color }} />
      </div>

      {error && <div className="inline-error">{error}</div>}
      {!context && !error && <div className="panel-loading">正在读取大楼档案…</div>}

      {context && (
        <div className="task-panel__body">
          <section className="detail-block detail-block--summary">
            <p>{context.task.summary || '暂无项目摘要。'}</p>
            {context.task.brief && <p className="muted-copy">{context.task.brief}</p>}
          </section>

          <div className="meta-grid">
            <div><span>楼层</span><strong>{context.subtasks.length}</strong></div>
            <div><span>优先级</span><strong>{context.task.priority}</strong></div>
            <div><span>版本</span><strong>v{context.task.version}</strong></div>
            <div><span>更新</span><strong>{formatDate(context.task.updated_at)}</strong></div>
          </div>

          <section className="detail-block">
            <div className="block-heading">
              <h4>楼层 / 子任务</h4>
              <span>{context.subtasks.filter((item) => item.status === 'done').length} / {context.subtasks.length}</span>
            </div>
            <div className="floor-stack">
              {context.subtasks.length === 0 && <p className="empty-copy">尚未划分楼层。</p>}
              {context.subtasks.map((floor, index) => (
                <div className={`floor-row floor-row--${floor.status}`} key={floor.id}>
                  <span className="floor-number">{String(index + 1).padStart(2, '0')}</span>
                  <span className="floor-title">{floor.title}</span>
                  <span className="floor-status">{floor.status === 'done' ? '✓' : floor.status === 'active' ? '◆' : '◇'}</span>
                </div>
              ))}
            </div>
          </section>

          {handoff && (
            <section className="handoff-card">
              <div className="handoff-card__heading">
                <span>交接包</span>
                <time>{formatDate(handoff.created_at)}</time>
              </div>
              <h4>{handoff.goal}</h4>
              <p>{handoff.status_summary}</p>
              <ListBlock title="已完成" items={handoff.completed} />
              <ListBlock title="正在施工" items={handoff.in_progress} tone="active" />
              <ListBlock title="阻塞" items={handoff.blockers} tone="danger" />
              <ListBlock title="下一步" items={handoff.next_actions} tone="next" />
              <ListBlock title="关键文件" items={handoff.important_files} />
              <ListBlock title="风险" items={handoff.risks} tone="danger" />
              <button className="secondary-button full-button" onClick={() => onCopy(handoffText, '继续施工提示词')}>
                复制交接与继续施工提示词
              </button>
            </section>
          )}

          <section className="detail-block">
            <h4>最近施工记录</h4>
            <div className="event-timeline">
              {context.recent_events.length === 0 && <p className="empty-copy">暂无施工记录。</p>}
              {context.recent_events.slice(0, 8).map((event) => (
                <div className="event-row" key={event.id}>
                  <span className="event-dot" />
                  <div>
                    <strong>{eventName(event.type)}</strong>
                    <p>{String(event.payload.summary || event.payload.status_summary || event.payload.title || event.actor_type)}</p>
                  </div>
                  <time>{formatDate(event.created_at)}</time>
                </div>
              ))}
            </div>
          </section>
        </div>
      )}
    </aside>
  )
}
