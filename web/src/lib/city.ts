import type { CityBuilding, District, TaskStatus } from '../types'

export const DISTRICTS: Record<District, { name: string; color: string; soft: string }> = {
  technology: { name: '技术区', color: '#73E2D1', soft: '#183b3a' },
  research: { name: '研究区', color: '#D6AD68', soft: '#3b3321' },
  content: { name: '内容区', color: '#C68870', soft: '#3b2924' },
  private: { name: '私务区', color: '#8FAE84', soft: '#293628' },
  storage: { name: '仓储区', color: '#8C86AA', soft: '#2c293a' },
}

export const STATUS: Record<TaskStatus, { name: string; color: string; symbol: string }> = {
  active: { name: '施工中', color: '#F5C45E', symbol: '◆' },
  ready: { name: '待开工', color: '#68D8C7', symbol: '○' },
  blocked: { name: '受阻', color: '#FF746C', symbol: '!' },
  review: { name: '验收中', color: '#8DA7FF', symbol: '◐' },
  planned: { name: '规划中', color: '#B9B3A2', symbol: '◇' },
  done: { name: '已竣工', color: '#7FDF92', symbol: '✓' },
  archived: { name: '已封存', color: '#77776F', symbol: '×' },
}

export function districtOf(building: CityBuilding) {
  return DISTRICTS[building.district] ?? DISTRICTS.technology
}

export function statusOf(building: CityBuilding) {
  return STATUS[building.status] ?? STATUS.planned
}

export function formatDate(value?: string) {
  if (!value) return '—'
  return new Intl.DateTimeFormat('zh-CN', {
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
  }).format(new Date(value))
}

export function eventName(type: string) {
  return (
    {
      'task.created': '大楼奠基',
      'execution.started': '施工队进驻',
      'execution.checkpointed': '施工检查点',
      'handoff.created': '提交交接包',
      'task.released': '释放施工权',
      'task.completed': '大楼竣工',
    }[type] ?? type
  )
}
