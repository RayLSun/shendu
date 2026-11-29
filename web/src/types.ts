export type District = 'technology' | 'research' | 'content' | 'private' | 'storage'

export type TaskStatus = 'planned' | 'ready' | 'active' | 'blocked' | 'review' | 'done' | 'archived'

export interface CityPalace {
  name: string
  x: number
  z: number
  width: number
  depth: number
  height: number
}

export interface CityBuilding {
  id: string
  title: string
  status: TaskStatus
  district: District
  archetype:
    | 'oriental_mixed_tower'
    | 'multi_tier_pagoda'
    | 'courtyard_office'
    | 'gate_tower'
    | 'warehouse_longhouse'
    | 'garden_pavilion'
  priority: 'low' | 'medium' | 'high' | 'critical'
  progress: number
  floors: number
  width: number
  depth: number
  height: number
  x: number
  z: number
  is_landmark: boolean
  dependencies?: string[]
}

export interface City {
  palace: CityPalace
  buildings: CityBuilding[]
  buffer: number
}

export interface Task {
  id: string
  workspace_id: string
  title: string
  slug: string
  summary: string
  brief?: string
  acceptance_criteria?: string
  status: TaskStatus
  priority: string
  district: District
  scale: string
  progress: number
  version: number
  owner_agent_id?: string
  current_handoff_id?: string
  created_at: string
  updated_at: string
}

export interface Subtask {
  id: string
  task_id: string
  title: string
  description?: string
  status: string
  order: number
}

export interface Handoff {
  id: string
  task_id: string
  goal: string
  status_summary: string
  completed: string[]
  in_progress: string[]
  blockers: string[]
  failed_attempts: string[]
  next_actions: string[]
  important_files: string[]
  risks: string[]
  created_by: string
  created_at: string
}

export interface Execution {
  id: string
  agent_id: string
  title: string
  summary?: string
  status: string
  started_at: string
  ended_at?: string
}

export interface Lease {
  id: string
  agent_id: string
  lease_until: string
  status: string
}

export interface Event {
  id: string
  type: string
  actor_type: string
  actor_id: string
  payload: Record<string, unknown>
  created_at: string
}

export interface TaskContext {
  task: Task
  subtasks: Subtask[]
  latest_handoff?: Handoff
  decisions: unknown[]
  artifacts: unknown[]
  recent_events: Event[]
  active_execution?: Execution
  active_lease?: Lease
}
