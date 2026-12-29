import { call } from '../api/client'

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
  name: string
  targetType: 'response' | 'resolution'
  targetDurationSeconds: number
  warningPercent: number
  scheduleName?: string
  timezone: string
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

export const listSchedules = () => call<{ schedules: SlaSchedule[] }>('GET', '/sla/schedules')
export const createSchedule = (body: SlaSchedule) => call<SlaSchedule>('POST', '/sla/schedules', body)
export const updateSchedule = (id: string, body: SlaSchedule) => call<SlaSchedule>('PUT', `/sla/schedules/${encodeURIComponent(id)}`, body)
export const deleteSchedule = (id: string) => call<undefined>('DELETE', `/sla/schedules/${encodeURIComponent(id)}`)

export const listDefinitions = (table?: string) =>
  call<{ definitions: SlaDefinition[] }>('GET', `/sla/definitions${table ? `?table=${encodeURIComponent(table)}` : ''}`)
export const createDefinition = (body: SlaDefinition) => call<SlaDefinition>('POST', '/sla/definitions', body)
export const updateDefinition = (id: string, body: SlaDefinition) => call<SlaDefinition>('PUT', `/sla/definitions/${encodeURIComponent(id)}`, body)
export const deleteDefinition = (id: string) => call<undefined>('DELETE', `/sla/definitions/${encodeURIComponent(id)}`)

export const listTaskTargets = (taskId: string) =>
  call<{ targets: TaskTarget[]; now: string }>('GET', `/sla/tasks/${encodeURIComponent(taskId)}`)
