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

export interface OnboardingInfo {
  executable: string
  command: string
  base_url: string
  version: string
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
  archived_at?: string
}

export interface Subtask {
  id: string
  workspace_id: string
  task_id: string
  title: string
  description?: string
  status: string
  order: number
  created_at: string
  updated_at: string
  completed_at?: string
}

export interface Handoff {
  id: string
  workspace_id: string
  task_id: string
  execution_id?: string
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
  workspace_id: string
  task_id: string
  subtask_id?: string
  agent_id: string
  session_external_id?: string
  title: string
  summary?: string
  status: string
  started_at: string
  ended_at?: string
  created_at: string
}

export interface Lease {
  id: string
  workspace_id: string
  task_id: string
  execution_id: string
  agent_id: string
  lease_until: string
  heartbeat_at: string
  status: string
  created_at: string
}

export interface Decision {
  id: string
  workspace_id: string
  task_id: string
  title: string
  context?: string
  decision: string
  rationale?: string
  created_by: string
  created_at: string
}

export interface Artifact {
  id: string
  workspace_id: string
  task_id: string
  execution_id?: string
  kind: string
  title: string
  uri: string
  metadata?: string
  created_at: string
}

export interface Event {
  id: string
  workspace_id: string
  task_id: string
  execution_id?: string
  type: string
  actor_type: string
  actor_id: string
  payload: Record<string, unknown>
  request_id?: string
  created_at: string
}

export interface TaskContext {
  task: Task
  subtasks: Subtask[]
  latest_handoff?: Handoff
  handoffs: Handoff[]
  decisions: Decision[]
  artifacts: Artifact[]
  executions: Execution[]
  recent_events: Event[]
  active_execution?: Execution
  active_lease?: Lease
}
