import { describe, expect, it } from 'vitest'
import { assessState, closedState, isReopen, otherOpenIncidents, resolvedState, settlesIncidents } from './api'

describe('problem workflow helpers', () => {
  it('recognizes reopen transitions from resolved and closed states', () => {
    expect(isReopen(resolvedState, assessState)).toBe(true)
    expect(isReopen(closedState, assessState)).toBe(true)
    expect(isReopen('101', assessState)).toBe(false)
    expect(isReopen(resolvedState, closedState)).toBe(false)
  })

  it('knows which resolutions help the callers', () => {
    expect(['fix_applied', 'risk_accepted', ''].every(settlesIncidents)).toBe(true)
    expect(['duplicate', 'canceled'].some(settlesIncidents)).toBe(false)
  })

  it('computes non-awaiting open incident counts without going negative', () => {
    expect(otherOpenIncidents({ openIncidents: 5, awaitingCount: 2 })).toBe(3)
    expect(otherOpenIncidents({ openIncidents: 1, awaitingCount: 1 })).toBe(0)
    expect(otherOpenIncidents({ openIncidents: 0, awaitingCount: 2 })).toBe(0)
  })
})
