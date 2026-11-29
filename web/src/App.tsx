import { useEffect, useMemo, useState } from 'react'
import CityScene from './components/CityScene'
import CreateTaskModal from './components/CreateTaskModal'
import OnboardingModal from './components/OnboardingModal'
import TaskPanel from './components/TaskPanel'
import { getCity } from './lib/api'
import { DISTRICTS, STATUS, statusOf } from './lib/city'
import type { City, CityBuilding, District, TaskStatus } from './types'

type Toast = { id: number; message: string } | null

function App() {
  const [city, setCity] = useState<City>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [selected, setSelected] = useState<CityBuilding>()
  const [showGuide, setShowGuide] = useState(false)
  const [showCreate, setShowCreate] = useState(false)
  const [visibleDistricts, setVisibleDistricts] = useState<Set<string>>(new Set(Object.keys(DISTRICTS)))
  const [toast, setToast] = useState<Toast>(null)

  async function refresh(silent = false) {
    if (!silent) setLoading(true)
    try {
      const next = await getCity()
      setCity(next)
      setError('')
      setSelected((current) => (current ? next.buildings.find((item) => item.id === current.id) : undefined))
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法连接神都')
    } finally {
      if (!silent) setLoading(false)
    }
  }

  useEffect(() => {
    refresh()
    const timer = window.setInterval(() => refresh(true), 10_000)
    return () => window.clearInterval(timer)
  }, [])

  useEffect(() => {
    if (!toast) return
    const timer = window.setTimeout(() => setToast(null), 2400)
    return () => window.clearTimeout(timer)
  }, [toast])

  const buildings = city?.buildings ?? []
  const counts = useMemo(() => {
    const result: Record<string, number> = {}
    for (const building of buildings) result[building.status] = (result[building.status] ?? 0) + 1
    return result
  }, [buildings])

  const activeCount = counts.active ?? 0
  const blockedCount = counts.blocked ?? 0
  const doneCount = counts.done ?? 0

  function toggleDistrict(key: string) {
    setVisibleDistricts((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      if (next.size === 0) next.add(key)
      return next
    })
  }

  async function copyText(text: string, label: string) {
    try {
      await navigator.clipboard.writeText(text)
    } catch {
      const textarea = document.createElement('textarea')
      textarea.value = text
      document.body.appendChild(textarea)
      textarea.select()
      document.execCommand('copy')
      textarea.remove()
    }
    setToast({ id: Date.now(), message: `${label}已复制` })
  }

  return (
    <main className="app-shell">
      <div className="scene-layer" aria-hidden={!city}>
        {city && (
          <CityScene
            city={city}
            visibleDistricts={visibleDistricts}
            selectedId={selected?.id}
            onSelect={setSelected}
          />
        )}
      </div>
      <div className="vignette" />
      <div className="atmosphere" />

      <header className="topbar">
        <div className="brand-block">
          <div className="brand-mark">
            <span>神</span>
          </div>
          <div>
            <h1>神都 <small>SHENDU</small></h1>
            <p>Agent 无关的持久任务城邦</p>
          </div>
        </div>
        <div className="topbar__actions">
          <div className="live-indicator"><i /> LOCAL · LIVE</div>
          <button className="secondary-button" onClick={() => setShowGuide(true)}>接入 Agent</button>
          <button className="primary-button" onClick={() => setShowCreate(true)}>＋ 新建大楼</button>
        </div>
      </header>

      <section className="city-overview" aria-label="城市概览">
        <div className="overview-heading">
          <span className="eyebrow">CITY OVERVIEW</span>
          <span>{buildings.length.toString().padStart(2, '0')} 栋建筑</span>
        </div>
        <div className="overview-stats">
          <div><strong>{activeCount}</strong><span>施工中</span></div>
          <div><strong>{blockedCount}</strong><span>受阻</span></div>
          <div><strong>{doneCount}</strong><span>已竣工</span></div>
        </div>
        <div className="divider" />
        <span className="section-label">城区筛选</span>
        <div className="district-list">
          {(Object.entries(DISTRICTS) as [District, (typeof DISTRICTS)[District]][]).map(([key, district]) => {
            const total = buildings.filter((building) => building.district === key).length
            return (
              <button
                key={key}
                className={`district-row ${visibleDistricts.has(key) ? 'is-visible' : ''}`}
                onClick={() => toggleDistrict(key)}
                aria-pressed={visibleDistricts.has(key)}
              >
                <span className="district-dot" style={{ background: district.color }} />
                <span>{district.name}</span>
                <small>{total}</small>
              </button>
            )
          })}
        </div>
        <div className="divider" />
        <span className="section-label">状态图例</span>
        <div className="status-legend">
          {(['active', 'ready', 'blocked', 'review', 'planned', 'done'] as TaskStatus[]).map((status) => (
            <div key={status}><span style={{ color: STATUS[status].color }}>{STATUS[status].symbol}</span>{STATUS[status].name}</div>
          ))}
        </div>
      </section>

      <div className="map-hint">
        <span className="mouse-glyph">◈</span>
        <div><strong>拖拽旋转 · 滚轮缩放</strong><small>点击大楼读取任务档案</small></div>
      </div>

      <div className="compass" aria-hidden="true">
        <span>北</span>
        <i />
      </div>

      {loading && (
        <div className="loading-state">
          <div className="loading-gate"><span /></div>
          <p>正在展开神都舆图</p>
        </div>
      )}

      {error && !city && (
        <div className="error-state">
          <span>!</span>
          <h2>无法展开城市</h2>
          <p>{error}</p>
          <button className="primary-button" onClick={() => refresh()}>重新连接</button>
        </div>
      )}

      {city && buildings.length === 0 && (
        <div className="empty-city">
          <span>城</span>
          <h2>神都尚且空旷</h2>
          <p>建立第一栋任务大楼，或交给 Agent 开始施工。</p>
          <button className="primary-button" onClick={() => setShowCreate(true)}>奠基第一栋大楼</button>
        </div>
      )}

      {selected && (
        <TaskPanel
          building={selected}
          onClose={() => setSelected(undefined)}
          onCopy={copyText}
        />
      )}

      {showGuide && <OnboardingModal onClose={() => setShowGuide(false)} onCopy={copyText} />}
      {showCreate && (
        <CreateTaskModal
          onClose={() => setShowCreate(false)}
          onCreated={(title) => {
            setShowCreate(false)
            setToast({ id: Date.now(), message: `${title} 已完成奠基` })
            refresh(true)
          }}
        />
      )}

      {toast && <div className="toast" key={toast.id}>✓ {toast.message}</div>}
    </main>
  )
}

export default App
