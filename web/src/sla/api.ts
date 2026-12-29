import { call } from '../api/client'
import type { Search } from '../ui/search'

export interface SlaWindow {
  dayOfWeek: number
  startMinute: number
  endMinute: number
}

export interface SlaHoliday {
  date: string
  name?: string
  annual?: boolean
}

export interface SlaSchedule {
  id?: string
  name: string
  timezone: string
  windows: SlaWindow[]
  holidays: SlaHoliday[]
}

export interface SlaDefinition {
  id?: string
  name: string
  table: string
  targetType: 'response' | 'resolution'
  durationSeconds: number
  warningPercent: number
  scheduleId?: string
  scheduleName?: string
  timezone?: string
  startCondition?: string
  pauseCondition?: string
  stopCondition?: string
  cancelCondition?: string
  active: boolean
  position: number
}

export interface TaskTarget {
  sys_id: string
  task: string
  definitionId?: string
  // What the person may not read is missing.
  name?: string
  targetType?: 'response' | 'resolution'
  scheduleName?: string
  timezone?: string
}

/** How far a target is. All of it is missing if the person may not read a part. */
export interface Progress {
  targetDurationSeconds: number
  warningPercent?: number
  stage: 'in_progress' | 'paused' | 'achieved' | 'breached' | 'cancelled'
  active: boolean
  hasBreached: boolean
  warningReached: boolean
  startTime: string
  plannedEndTime?: string
  warningTime?: string
  pauseTime?: string
  endTime?: string
  breachedAt?: string
  businessDurationSeconds: number
  businessPauseSeconds: number
  durationSeconds: number
  pauseDurationSeconds: number
  remainingBusinessSeconds: number
  businessPercentage: number
}

export interface ScheduleSummary { id: string; name: string; timezone: string; windows: number; holidays: number }

const part = (search: string, offset: number, limit: number) => new URLSearchParams({ search, offset: String(offset), limit: String(limit) })
export const listSchedules = (search: string, offset: number, limit: number, signal?: AbortSignal) =>
  call<{ schedules: ScheduleSummary[]; total: number }>('GET', `/sla/schedules?${part(search, offset, limit)}`, undefined, signal)
export const getSchedule = (id: string) => call<SlaSchedule>('GET', `/sla/schedules/${encodeURIComponent(id)}`)
export const findSchedules: Search = async (text, signal) => {
  const { data } = await listSchedules(text, 0, 20, signal)
  if (!data) throw new Error()
  return { options: data.schedules.map((s) => ({ value: s.id, label: `${s.name} (${s.timezone})` })), more: data.total > 20 }
}
export const createSchedule = (body: SlaSchedule) => call<SlaSchedule>('POST', '/sla/schedules', body)
export const updateSchedule = (id: string, body: SlaSchedule) => call<SlaSchedule>('PUT', `/sla/schedules/${encodeURIComponent(id)}`, body)
export const deleteSchedule = (id: string) => call<undefined>('DELETE', `/sla/schedules/${encodeURIComponent(id)}`)

export const listDefinitions = (search: string, offset: number, limit: number, signal?: AbortSignal) =>
  call<{ definitions: SlaDefinition[]; total: number }>('GET', `/sla/definitions?${part(search, offset, limit)}`, undefined, signal)
export const createDefinition = (body: SlaDefinition) => call<SlaDefinition>('POST', '/sla/definitions', body)
export const updateDefinition = (id: string, body: SlaDefinition) => call<SlaDefinition>('PUT', `/sla/definitions/${encodeURIComponent(id)}`, body)
export const deleteDefinition = (id: string) => call<undefined>('DELETE', `/sla/definitions/${encodeURIComponent(id)}`)

export const listTaskTargets = (taskId: string) =>
  call<{ targets: (TaskTarget & Partial<Progress>)[]; now: string }>('GET', `/sla/tasks/${encodeURIComponent(taskId)}`)
