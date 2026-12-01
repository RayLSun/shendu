import { useCallback, useEffect, useMemo, useState } from 'react'
import CityScene from './components/CityScene'
import CreateTaskModal from './components/CreateTaskModal'
import OnboardingModal from './components/OnboardingModal'
import TaskPanel from './components/TaskPanel'
import { getCity } from './lib/api'
import { DISTRICTS, STATUS } from './lib/city'
import type { City, CityBuilding, District, TaskStatus } from './types'

type Toast = { id: number; message: string } | null
type LiveMode = 'connecting' | 'live' | 'polling'
type StatusFilter = 'all' | TaskStatus

const LIVE_META: Record<LiveMode, { label: string; className: string }> = {
  connecting: { label: 'LOCAL · LINK', className: 'is-connecting' },
  live: { label: 'LOCAL · LIVE', className: 'is-live' },
  polling: { label: 'LOCAL · POLL', className: 'is-polling' },
}

const MANUAL_TASK_CREATION_ENABLED = false

function App() {
  const [city, setCity] = useState<City>()
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [selected, setSelected] = useState<CityBuilding>()
  const [showGuide, setShowGuide] = useState(false)
  const [showCreate, setShowCreate] = useState(false)
  const [visibleDistricts, setVisibleDistricts] = useState<Set<string>>(new Set(Object.keys(DISTRICTS)))
  const [toast, setToast] = useState<Toast>(null)
  const [liveMode, setLiveMode] = useState<LiveMode>('connecting')
  const [searchQuery, setSearchQuery] = useState('')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  const [contextRefreshKey, setContextRefreshKey] = useState(0)

  const refresh = useCallback(async (silent = false) => {
    if (!silent) setLoading(true)
    try {
      const next = await getCity()
      setCity(next)
      setError('')
      setContextRefreshKey((current) => current + 1)
      setSelected((current) => (current ? next.buildings.find((item) => item.id === current.id) : undefined))
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : '无法连接神都')
    } finally {
      if (!silent) setLoading(false)
    }
  }, [])

  useEffect(() => {
    refresh()
    const timer = window.setInterval(() => refresh(true), 10_000)
    return () => window.clearInterval(timer)
  }, [refresh])

  useEffect(() => {
    let refreshTimer: number | undefined
    const source = new EventSource('/api/v1/events/stream')

    source.onopen = () => setLiveMode('live')
    source.onmessage = () => {
      window.clearTimeout(refreshTimer)
      refreshTimer = window.setTimeout(() => refresh(true), 250)
    }
    source.onerror = () => setLiveMode('polling')

    return () => {
      window.clearTimeout(refreshTimer)
      source.close()
    }
  }, [refresh])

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

  const searchResults = useMemo(() => {
    const query = searchQuery.trim().toLocaleLowerCase('zh-CN')
    if (!query) return []
    return buildings
      .filter((building) => {
        const district = DISTRICTS[building.district] ?? DISTRICTS.technology
        const status = STATUS[building.status] ?? STATUS.planned
        return [building.title, building.id, district.name, status.name]
          .some((value) => value.toLocaleLowerCase('zh-CN').includes(query))
      })
      .slice(0, 8)
  }, [buildings, searchQuery])

  const searchIds = useMemo(() => searchResults.map((building) => building.id), [searchResults])

  function toggleDistrict(key: string) {
    setVisibleDistricts((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      if (next.size === 0) next.add(key)
      return next
    })
  }

  function selectBuilding(building: CityBuilding, reveal = false) {
    setSelected(building)
    if (reveal) {
      setVisibleDistricts((current) => {
        if (current.has(building.district)) return current
        const next = new Set(current)
        next.add(building.district)
        return next
      })
      setStatusFilter('all')
    }
  }

  function chooseSearchResult(building: CityBuilding) {
    selectBuilding(building, true)
    setSearchQuery('')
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
            statusFilter={statusFilter}
            searchIds={searchIds}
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
          <div className={`live-indicator ${LIVE_META[liveMode].className}`} title={liveMode === 'live' ? '事件流已连接' : '事件流重连中，城市仍会定时刷新'}>
            <i /> {LIVE_META[liveMode].label}
          </div>
          <button className="secondary-button" onClick={() => setShowGuide(true)}>接入 Agent</button>
          {MANUAL_TASK_CREATION_ENABLED && (
            <button className="primary-button" onClick={() => setShowCreate(true)}>＋ 新建大楼</button>
          )}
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

        <div className="city-search">
          <span className="section-label">搜索大楼</span>
          <input
            value={searchQuery}
            onChange={(event) => setSearchQuery(event.target.value)}
            placeholder="名称 / ID / 城区 / 状态"
            aria-label="搜索大楼"
          />
          {searchQuery.trim() && (
            <div className="search-results" role="listbox" aria-label="搜索结果">
              {searchResults.length === 0 && <p>没有匹配的大楼</p>}
              {searchResults.map((building) => {
                const district = DISTRICTS[building.district] ?? DISTRICTS.technology
                const status = STATUS[building.status] ?? STATUS.planned
                return (
                  <button
                    type="button"
                    role="option"
                    aria-selected={selected?.id === building.id}
                    key={building.id}
                    onClick={() => chooseSearchResult(building)}
                  >
                    <span className="search-result__mark" style={{ color: status.color }}>{status.symbol}</span>
                    <span>
                      <strong>{building.title}</strong>
                      <small>{district.name} · {status.name} · {building.progress}%</small>
                    </span>
                  </button>
                )
              })}
            </div>
          )}
        </div>

        <label className="status-filter">
          <span className="section-label">状态筛选</span>
          <select value={statusFilter} onChange={(event) => setStatusFilter(event.target.value as StatusFilter)}>
            <option value="all">全部状态</option>
            {(Object.entries(STATUS) as [TaskStatus, (typeof STATUS)[TaskStatus]][]).map(([key, status]) => (
              <option key={key} value={key}>{status.symbol} {status.name}</option>
            ))}
          </select>
        </label>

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
        <div><strong>固定城市视角</strong><small>点击大楼，在右侧查看任务核心信息</small></div>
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
          <p>接入 Agent 后，第一条任务会自动在这里创建第一栋大楼。</p>
          <button className="secondary-button" onClick={() => setShowGuide(true)}>接入 Agent</button>
        </div>
      )}

      {selected && (
        <TaskPanel
          building={selected}
          refreshKey={contextRefreshKey}
          onClose={() => setSelected(undefined)}
          onCopy={copyText}
        />
      )}

      {showGuide && <OnboardingModal onClose={() => setShowGuide(false)} onCopy={copyText} />}
      {MANUAL_TASK_CREATION_ENABLED && showCreate && (
        <CreateTaskModal
          onClose={() => setShowCreate(false)}
          onCreated={(title) => {
            setShowCreate(false)
            setToast({ id: Date.now(), message: `${title} 已完成奠基` })
            refresh(true)
          }}
        />
      )}

      {toast && <div className="toast" key={toast.id}>{`✓ ${toast.message}`}</div>}
    </main>
  )
}

export default App
