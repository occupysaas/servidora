import { expect, it } from 'vitest'
import type { Form } from './api'
import { toLocal, toUTC, usualColumns } from './fields'

it('changes a time to where the person is and back', () => {
  for (const utc of ['2026-12-28 09:30:00', '2026-07-01 23:59:00', '']) expect(toUTC(toLocal(utc))).toBe(utc)
})

it('starts a list with the name and leaves long fields out', () => {
  const field = (name: string, maxLength = 40) => ({ name, label: name, type: 'text' as const, maxLength })
  const form = { title: 'name', fields: [field('a'), field('text', 4000), field('name'), { name: 'notes', label: '', type: 'journal' as const }, field('b')] }
  expect(usualColumns(form as unknown as Form)).toEqual(['name', 'a', 'b'])
})
