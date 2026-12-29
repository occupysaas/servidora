import { call } from '../api/client'

export interface LinkedTask {
  id: string
  number: string
  name: string
  state: string
  stateValue: string
  holdReason?: string
  active: boolean
}

export interface ProblemStep {
  state: string
  label: string
}

/** Workflow state and linked tasks for a problem. */
export interface Problem {
  state: string
  stateValue: string
  knownError: boolean
  /** Empty also if the person may not read it. */
  workaround: string
  write: boolean
  next: ProblemStep[]
  incidents: LinkedTask[]
  moreIncidents: boolean
  openIncidents: number
  awaitingCount: number
  changes: LinkedTask[]
  moreChanges: boolean
  /** Whether the person can add an incident or a change for it. */
  newIncident: boolean
  newChange: boolean
}

export const resolvedState = '106'
export const closedState = '107'
export const assessState = '102'

export const getProblem = (id: string) => call<Problem>('GET', `/problems/${encodeURIComponent(id)}`)
export const shareWorkaround = (id: string, internal: boolean, workaround: string) =>
  call<{ updated: number }>('POST', `/problems/${encodeURIComponent(id)}/workaround`, { internal, workaround })

/** Says whether moving from `current` to `target` reopens a solved problem. */
export const isReopen = (current: string, target: string) =>
  (current === resolvedState || current === closedState) && target === assessState

/** Says whether incidents that wait for the problem are resolved with it. */
export const settlesIncidents = (resolutionCode: string) => !['duplicate', 'canceled'].includes(resolutionCode)

/** Open linked incidents that are not on hold awaiting this problem. */
export const otherOpenIncidents = (problem: Pick<Problem, 'openIncidents' | 'awaitingCount'>) =>
  Math.max(0, problem.openIncidents - problem.awaitingCount)
