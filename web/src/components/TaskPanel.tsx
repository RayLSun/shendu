import { useEffect, useMemo, useState } from 'react'
import { getTaskContext } from '../lib/api'
import { formatDate, eventName, STATUS, DISTRICTS } from '../lib/city'
import type { Artifact, CityBuilding, Execution, Handoff, TaskContext } from '../types'

interface TaskPanelProps {
  building: CityBuilding
  refreshKey?: number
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

function HandoffContent({ handoff }: { handoff: Handoff }) {
  return (
    <>
      <h4>{handoff.goal}</h4>
      <p>{handoff.status_summary}</p>
      <ListBlock title="已完成" items={handoff.completed} />
      <ListBlock title="正在施工" items={handoff.in_progress} tone="active" />
      <ListBlock title="失败尝试" items={handoff.failed_attempts} tone="danger" />
      <ListBlock title="阻塞" items={handoff.blockers} tone="danger" />
      <ListBlock title="下一步" items={handoff.next_actions} tone="next" />
      <ListBlock title="关键文件" items={handoff.important_files} />
      <ListBlock title="风险" items={handoff.risks} tone="danger" />
    </>
  )
}

function artifactKind(kind: string) {
  return ({
    attachment: '附件',
    transcript: '会话转录',
    file: '文件',
    link: '链接',
    commit: '提交',
    url: '链接',
  }[kind] ?? kind)
}

function artifactCanDownload(artifact: Artifact) {
  return artifact.kind === 'attachment' || artifact.kind === 'transcript'
}

function artifactHref(artifact: Artifact) {
  if (artifactCanDownload(artifact)) return `/api/v1/artifacts/${encodeURIComponent(artifact.id)}/download`
  return artifact.uri
}

function executionState(execution: Execution, activeID?: string) {
  if (execution.id === activeID || execution.status === 'running') return { label: '施工中', className: 'is-active' }
  if (execution.status === 'failed') return { label: '失败', className: 'is-failed' }
  if (execution.status === 'abandoned') return { label: '已中断', className: 'is-abandoned' }
  return { label: '已完成', className: 'is-completed' }
}

export default function TaskPanel({ building, refreshKey = 0, onClose, onCopy }: TaskPanelProps) {
  const [context, setContext] = useState<TaskContext>()
  const [error, setError] = useState('')
  const status = STATUS[building.status] ?? STATUS.planned
  const district = DISTRICTS[building.district] ?? DISTRICTS.technology

  useEffect(() => {
    let cancelled = false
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
  }, [building.id, refreshKey])

  const handoff = context?.latest_handoff
  const previousHandoffs = useMemo(
    () => [...(context?.handoffs ?? [])].reverse().filter((item) => item.id !== handoff?.id),
    [context?.handoffs, handoff?.id],
  )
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
      latest?.failed_attempts?.length ? `失败尝试：\n- ${latest.failed_attempts.join('\n- ')}` : '',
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
          <p className="task-panel__id">任务 ID · {building.id}</p>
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
            <div className="core-summary-label">核心信息</div>
            <p>{context.task.summary || '暂无项目摘要。'}</p>
            {context.task.brief && <p className="muted-copy">{context.task.brief}</p>}
          </section>

          <div className="meta-grid">
            <div><span>楼层</span><strong>{context.subtasks.filter((item) => item.status === 'done').length} / {context.subtasks.length}</strong></div>
            <div><span>优先级</span><strong>{context.task.priority}</strong></div>
            <div><span>施工队</span><strong>{context.active_execution?.agent_id ?? '待接入'}</strong></div>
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
                  <span className="floor-number">{String(floor.order + 1).padStart(2, '0')}</span>
                  <span className="floor-title">{floor.title}</span>
                  <span className="floor-status">{floor.status === 'done' ? '✓' : floor.status === 'active' ? '◆' : '◇'}</span>
                </div>
              ))}
            </div>
          </section>

          {handoff && (
            <section className="handoff-card">
              <div className="handoff-card__heading">
                <span>最新交接包</span>
                <time>{formatDate(handoff.created_at)}</time>
              </div>
              <HandoffContent handoff={handoff} />
              <button className="secondary-button full-button" onClick={() => onCopy(handoffText, '继续施工提示词')}>
                复制交接与继续施工提示词
              </button>
            </section>
          )}

          {context.active_execution && (
            <section className="active-build-card">
              <span className="active-build-card__pulse" />
              <div>
                <span>当前施工队</span>
                <strong>{context.active_execution.agent_id}</strong>
                <small>{context.active_execution.title}</small>
              </div>
              {context.active_lease && <time>租约至 {formatDate(context.active_lease.lease_until)}</time>}
            </section>
          )}

          <section className="detail-block">
            <div className="block-heading">
              <h4>决策档案</h4>
              <span>{context.decisions.length}</span>
            </div>
            {context.decisions.length === 0 && <p className="empty-copy">暂无已记录决策。</p>}
            <div className="decision-list">
              {context.decisions.map((decision) => (
                <article className="decision-card" key={decision.id}>
                  <div className="record-card__heading">
                    <h5>{decision.title}</h5>
                    <time>{formatDate(decision.created_at)}</time>
                  </div>
                  <p className="decision-card__choice">{decision.decision}</p>
                  {decision.context && <p><strong>背景：</strong>{decision.context}</p>}
                  {decision.rationale && <p><strong>理由：</strong>{decision.rationale}</p>}
                  <small>记录者 · {decision.created_by}</small>
                </article>
              ))}
            </div>
          </section>

          <section className="detail-block">
            <div className="block-heading">
              <h4>产物与附件</h4>
              <span>{context.artifacts.length}</span>
            </div>
            {context.artifacts.length === 0 && <p className="empty-copy">暂无产物记录。</p>}
            <div className="artifact-list">
              {context.artifacts.map((artifact) => (
                <article className="artifact-card" key={artifact.id}>
                  <div>
                    <span className="artifact-kind">{artifactKind(artifact.kind)}</span>
                    <h5>{artifact.title}</h5>
                    <small>{artifact.uri}</small>
                  </div>
                  <div className="artifact-card__actions">
                    {artifactHref(artifact) ? (
                      <a
                        className="artifact-link"
                        href={artifactHref(artifact)}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {artifactCanDownload(artifact) ? '下载' : '打开'}
                      </a>
                    ) : (
                      <span className="artifact-link is-disabled">仅记录</span>
                    )}
                    <time>{formatDate(artifact.created_at)}</time>
                  </div>
                </article>
              ))}
            </div>
          </section>

          <section className="detail-block">
            <div className="block-heading">
              <h4>施工队记录</h4>
              <span>{context.executions.length}</span>
            </div>
            {context.executions.length === 0 && <p className="empty-copy">暂无 Agent 执行记录。</p>}
            <div className="execution-list">
              {context.executions.map((execution) => {
                const executionMeta = executionState(execution, context.active_execution?.id)
                return (
                  <article className={`execution-card ${executionMeta.className}`} key={execution.id}>
                    <div className="execution-card__top">
                      <span>{execution.agent_id}</span>
                      <span className="execution-status">{executionMeta.label}</span>
                    </div>
                    <h5>{execution.title}</h5>
                    {execution.summary && <p>{execution.summary}</p>}
                    <time>{formatDate(execution.started_at)} → {execution.ended_at ? formatDate(execution.ended_at) : '进行中'}</time>
                  </article>
                )
              })}
            </div>
          </section>

          {previousHandoffs.length > 0 && (
            <section className="detail-block handoff-history">
              <div className="block-heading">
                <h4>历史交接</h4>
                <span>{previousHandoffs.length}</span>
              </div>
              <div className="handoff-history__list">
                {previousHandoffs.map((item, index) => (
                  <details key={item.id} open={index === 0}>
                    <summary>
                      <span>{item.goal}</span>
                      <time>{formatDate(item.created_at)}</time>
                    </summary>
                    <div className="handoff-history__body">
                      <HandoffContent handoff={item} />
                      <small>交接者 · {item.created_by}</small>
                    </div>
                  </details>
                ))}
              </div>
            </section>
          )}

          <section className="detail-block">
            <h4>最近施工记录</h4>
            <div className="event-timeline">
              {context.recent_events.length === 0 && <p className="empty-copy">暂无施工记录。</p>}
              {context.recent_events.slice(0, 12).map((event) => (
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
