import type { City, Handoff, OnboardingInfo, TaskContext } from '../types'

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const response = await fetch(url, init)
  if (!response.ok) {
    let message = `${response.status} ${response.statusText}`
    try {
      const body = await response.json()
      message = body?.error?.message ?? message
    } catch {
      // Keep the HTTP status when the body is not JSON.
    }
    throw new Error(message)
  }
  return response.json() as Promise<T>
}

export function getCity(): Promise<City> {
  return request<City>('/api/v1/city')
}

export function getOnboardingInfo(): Promise<OnboardingInfo> {
  return request<OnboardingInfo>('/api/v1/onboarding')
}

function arrayOrEmpty<T>(value: T[] | null | undefined): T[] {
  return Array.isArray(value) ? value : []
}

function normalizeHandoff(handoff: Handoff): Handoff {
  return {
    ...handoff,
    completed: arrayOrEmpty(handoff.completed),
    in_progress: arrayOrEmpty(handoff.in_progress),
    blockers: arrayOrEmpty(handoff.blockers),
    failed_attempts: arrayOrEmpty(handoff.failed_attempts),
    next_actions: arrayOrEmpty(handoff.next_actions),
    important_files: arrayOrEmpty(handoff.important_files),
    risks: arrayOrEmpty(handoff.risks),
  }
}

export async function getTaskContext(taskId: string): Promise<TaskContext> {
  const context = await request<TaskContext>(`/api/v1/tasks/${encodeURIComponent(taskId)}`)
  return {
    ...context,
    subtasks: arrayOrEmpty(context.subtasks),
    latest_handoff: context.latest_handoff ? normalizeHandoff(context.latest_handoff) : undefined,
    handoffs: arrayOrEmpty(context.handoffs).map(normalizeHandoff),
    decisions: arrayOrEmpty(context.decisions),
    artifacts: arrayOrEmpty(context.artifacts),
    executions: arrayOrEmpty(context.executions),
    recent_events: arrayOrEmpty(context.recent_events),
  }
}

export interface CreateTaskInput {
  title: string
  summary: string
  district: string
  scale: string
  priority: string
  subtasks: string[]
}

export function createTask(input: CreateTaskInput) {
  return request('/api/v1/tasks', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'Idempotency-Key': crypto.randomUUID(),
    },
    body: JSON.stringify(input),
  })
}
