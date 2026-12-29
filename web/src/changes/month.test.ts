import { expect, test } from 'vitest'
import { daysOf, isMonth, monthAfter, on } from './month'

test('a month has whole weeks', () => {
  const days = daysOf('2027-01', 'de')
  expect(days).toHaveLength(35)
  expect([days[0]!.getMonth(), days[0]!.getDate()]).toEqual([11, 28])
  expect(days.every((d, i) => d.getDay() === (i + 1) % 7 && d.getHours() === 0)).toBe(true)
  // With a day that the clocks change on.
  expect(new Set(daysOf('2027-03', 'de').map((d) => d.toDateString())).size).toBe(35)
})

test('months follow each other', () => {
  expect(monthAfter('2026-12', 1)).toBe('2027-01')
  expect(monthAfter('2027-01', -1)).toBe('2026-12')
  expect(['2027-13', '2027-1', '', '0000-01'].some(isMonth)).toBe(false)
})

test('something can take more than a day', () => {
  const all = [{ start: new Date(2027, 0, 1, 22), end: new Date(2027, 0, 3) }]
  expect([1, 2, 3].map((d) => on(all, new Date(2027, 0, d)).length)).toEqual([1, 1, 0])
})
