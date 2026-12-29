import { expect, it } from 'vitest'
import type { Form } from './api'
import { partsOf, readUTC, toLocal, toUTC, usualColumns } from './fields'

it('changes a time to where the person is and back', () => {
  for (const utc of ['2026-12-28 09:30:00', '2026-07-01 23:59:00', '']) expect(toUTC(toLocal(utc))).toBe(utc)
})

it('reads every form in which a query can have a time', () => {
  for (const text of ['2026-12-28 12:00:00', '2026-12-28T12:00:00Z', '2026-12-28T13:00:00+01:00']) expect(readUTC(text).toISOString()).toBe('2026-12-28T12:00:00.000Z')
  expect(readUTC('2026-12-28').toISOString()).toBe('2026-12-28T00:00:00.000Z')
  expect(toLocal('soon')).toBe('')
  expect(toUTC('incomplete')).toBe('')
})

it('starts a list with the name and leaves long fields out', () => {
  const field = (name: string, maxLength = 40) => ({ name, label: name, type: 'text' as const, maxLength })
  const form = { title: 'name', fields: [field('a'), field('text', 4000), field('name'), { name: 'notes', label: '', type: 'journal' as const }, field('b')] }
  expect(usualColumns(form as unknown as Form)).toEqual(['name', 'a', 'b'])
  expect(usualColumns({ fields: [form.fields[3]] } as unknown as Form)).toEqual(['sys_created_on'])
})

it('keeps the order that someone chose', () => {
  const field = (name: string) => ({ name, label: name, type: 'text' as const })
  const form = { fields: [field('a'), field('b'), field('c')], sections: [{ label: 'One', fields: ['c', 'gone', 'a'] }, { label: 'Two', fields: ['b'] }] } as unknown as Form
  expect(partsOf(form, (f) => f.name !== 'b').map((p) => [p.label, p.fields.map((f) => f.name)])).toEqual([['One', ['c', 'a']]])
})
