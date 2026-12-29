import { describe, expect, it } from 'vitest'
import type { FlowStep } from './api'
import { countSteps, moveStep, nextStepId, putStep, removeStep } from './steps'

const sample: FlowStep[] = [
  { id: 'step_1', name: 'Set priority', kind: 'update_record', field: 'priority', value: '1' },
  {
    id: 'step_2',
    name: 'Check critical',
    kind: 'condition',
    check: 'record',
    condition: 'priority=1',
    thenSteps: [{ id: 'step_3', name: 'Open task', kind: 'create_task', taskTable: 'task', shortDescription: 'Respond' }],
    elseSteps: [],
  },
]

describe('flow step tree helpers', () => {
  it('counts nested steps and generates unique IDs', () => {
    expect(countSteps(sample)).toBe(3)
    expect(nextStepId(sample)).toBe('step_4')
  })

  it('adds, edits, moves, and removes steps without mutating input', () => {
    const added = putStep(sample, [{ index: 1, branch: 'else' }], 0, {
      id: 'step_4',
      name: 'Wait 15m',
      kind: 'wait',
      waitKind: 'duration',
      durationMinutes: 15,
    })
    expect(countSteps(added)).toBe(4)
    expect(countSteps(sample)).toBe(3)

    const moved = moveStep(added, [], 0, 1)
    expect(moved.map((s) => s.id)).toEqual(['step_2', 'step_1'])

    const removed = removeStep(added, [{ index: 1, branch: 'then' }], 0)
    expect(countSteps(removed)).toBe(3)
    expect(removed[1]?.thenSteps).toEqual([])
  })
})
