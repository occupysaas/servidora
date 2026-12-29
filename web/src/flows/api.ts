import { call } from '../api/client'
import type { Rule as ApprovalRule } from '../approvals/api'

export type TriggerEvent = 'create' | 'update' | 'both'
export type StepKind = 'update_record' | 'create_task' | 'approval' | 'condition' | 'wait'
export type WaitKind = 'condition' | 'duration'
export type ConditionCheck = 'record' | 'last_approval'
export type RejectAction = 'stop' | 'continue'
export type RunStatus = 'running' | 'waiting' | 'completed' | 'failed' | 'cancelled'

export interface FlowStep {
  id: string
  name: string
  kind: StepKind
  field?: string
  value?: string
  taskTable?: string
  shortDescription?: string
  description?: string
  assignmentGroup?: string
  assignmentGroupName?: string
  assignedTo?: string
  assignedToName?: string
  priority?: string
  waitForClose?: boolean
  approval?: ApprovalRule
  onReject?: RejectAction
  check?: ConditionCheck
  condition?: string
  approvalOutcome?: 'approved' | 'rejected'
  thenSteps?: FlowStep[]
  elseSteps?: FlowStep[]
  waitKind?: WaitKind
  durationMinutes?: number
}

export interface Flow {
  id: string
  name: string
  description?: string
  table: string
  tableLabel?: string
  triggerEvent: TriggerEvent
  triggerCondition?: string
  steps: FlowStep[]
  active: boolean
  revision: number
  createdAt: string
  createdBy: string
  updatedAt: string
  updatedBy: string
}

export interface FlowInput {
  name: string
  description?: string
  table: string
  triggerEvent: TriggerEvent
  triggerCondition?: string
  steps: FlowStep[]
  active?: boolean
  revision?: number
}

export interface FlowSummary {
  id: string
  name: string
  description?: string
  table: string
  tableLabel: string
  triggerEvent: TriggerEvent
  triggerCondition?: string
  active: boolean
  stepCount: number
  revision: number
  updatedAt: string
}

export interface FlowRunSummary {
  id: string
  flowId: string
  flowName: string
  flowRevision: number
  table: string
  recordId: string
  status: RunStatus
  waitingKind?: string
  waitingStepId?: string
  waitingCondition?: string
  waitingTaskId?: string
  resumeAt?: string
  lastApproval?: string
  lastTaskState?: string
  stepsExecuted: number
  triggeredBy: string
  errorMessage?: string
  startedAt: string
  updatedAt: string
  finishedAt?: string
}

export interface FlowRunStep {
  id: number
  stepId: string
  stepName: string
  stepKind: string
  status: string
  detail: Record<string, unknown>
  at: string
}

export interface FlowRun extends FlowRunSummary {
  steps: FlowRunStep[]
}

const at = (id: string, rest = '') => `/flows/${encodeURIComponent(id)}${rest}`

export const listFlows = (search: string, offset: number, limit: number, signal?: AbortSignal) =>
  call<{ flows: FlowSummary[]; total: number }>('GET', `/flows?${new URLSearchParams({ search, offset: String(offset), limit: String(limit) })}`, undefined, signal)

export const getFlow = (id: string) => call<Flow>('GET', at(id))

export const createFlow = (input: FlowInput) => call<Flow>('POST', '/flows', input)

export const updateFlow = (id: string, input: FlowInput) => call<Flow>('PUT', at(id), input)

export const deleteFlow = (id: string) => call<void>('DELETE', at(id))

export const listFlowRuns = (id: string, status: string, offset: number, limit: number, signal?: AbortSignal) => {
  const params = new URLSearchParams({ offset: String(offset), limit: String(limit) })
  if (status) params.set('status', status)
  return call<{ runs: FlowRunSummary[]; total: number }>('GET', at(id, `/runs?${params}`), undefined, signal)
}

export const getFlowRun = (runId: string) => call<FlowRun>('GET', `/flow-runs/${encodeURIComponent(runId)}`)

export const cancelFlowRun = (runId: string) => call<FlowRun>('POST', `/flow-runs/${encodeURIComponent(runId)}/cancel`, {})
