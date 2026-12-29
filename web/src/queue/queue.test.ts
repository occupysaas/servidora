import { expect, test } from 'vitest'
import { filterOf } from './queue'

const now = new Date('2026-12-29T10:20:30.456Z')
test('every view only has open tasks', () => {
  expect(filterOf('mine', now)).toBe('active=true^assigned_to=javascript:gs.getUserID()')
  expect(filterOf('groups', now)).toBe('active=true^assignment_groupINjavascript:gs.getUser().getMyGroups()')
})
test('overdue tasks are mine or those of my groups', () => {
  expect(filterOf('overdue', now)).toBe('active=true^due_date<2026-12-29 10:20:30^assigned_to=javascript:gs.getUserID()^ORassignment_groupINjavascript:gs.getUser().getMyGroups()')
})
