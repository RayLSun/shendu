import type { City, TaskContext } from '../types'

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

export function getTaskContext(taskId: string): Promise<TaskContext> {
  return request<TaskContext>(`/api/v1/tasks/${encodeURIComponent(taskId)}`)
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
