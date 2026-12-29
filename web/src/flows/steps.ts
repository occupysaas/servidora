import type { FlowStep } from './api'

export const MAX_FLOW_STEPS = 50
export const MAX_NEST_DEPTH = 5

export interface BranchRef {
  index: number
  branch: 'then' | 'else'
}

export type BranchPath = readonly BranchRef[]

export function cloneSteps(steps: readonly FlowStep[]): FlowStep[] {
  return JSON.parse(JSON.stringify(steps)) as FlowStep[]
}

export function countSteps(steps: readonly FlowStep[]): number {
  let total = 0
  for (const step of steps) {
    total++
    if (step.kind === 'condition') {
      total += countSteps(step.thenSteps ?? []) + countSteps(step.elseSteps ?? [])
    }
  }
  return total
}

function collectIds(steps: readonly FlowStep[], ids: Set<string>) {
  for (const step of steps) {
    if (step.id) ids.add(step.id)
    if (step.kind === 'condition') {
      collectIds(step.thenSteps ?? [], ids)
      collectIds(step.elseSteps ?? [], ids)
    }
  }
}

export function nextStepId(steps: readonly FlowStep[]): string {
  const ids = new Set<string>()
  collectIds(steps, ids)
  for (let i = 1; ; i++) {
    const id = `step_${i}`
    if (!ids.has(id)) return id
  }
}

export function getBranch(root: FlowStep[], path: BranchPath): FlowStep[] {
  let list = root
  for (const ref of path) {
    const parent = list[ref.index]
    if (!parent) return []
    if (ref.branch === 'then') {
      parent.thenSteps ??= []
      list = parent.thenSteps
    } else {
      parent.elseSteps ??= []
      list = parent.elseSteps
    }
  }
  return list
}

export function putStep(root: readonly FlowStep[], path: BranchPath, index: number, step: FlowStep): FlowStep[] {
  const copy = cloneSteps(root)
  const list = getBranch(copy, path)
  if (index >= list.length) list.push(step)
  else list[index] = step
  return copy
}

export function moveStep(root: readonly FlowStep[], path: BranchPath, from: number, to: number): FlowStep[] {
  const copy = cloneSteps(root)
  const list = getBranch(copy, path)
  if (from < 0 || from >= list.length || to < 0 || to >= list.length || from === to) return copy
  list.splice(to, 0, ...list.splice(from, 1))
  return copy
}

export function removeStep(root: readonly FlowStep[], path: BranchPath, index: number): FlowStep[] {
  const copy = cloneSteps(root)
  const list = getBranch(copy, path)
  if (index >= 0 && index < list.length) list.splice(index, 1)
  return copy
}
