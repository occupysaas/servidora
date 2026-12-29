import { afterEach, expect, it, vi } from 'vitest'
import { nameFor } from './api'
import { canUndo, undo, type Entry } from './undo'

it('makes a name for programs', () => {
  expect(nameFor('Due date')).toBe('due_date')
  expect(nameFor('  2nd Größe (é) ')).toBe('nd_grosse_e')
  expect(nameFor('תאריך')).toBe('')
  expect(nameFor('x'.repeat(100))).toHaveLength(80)
})

const entry = (action: Entry['action'], detail: Entry['detail']): Entry => ({ id: 1, at: '', by: '', table: 'thing', action, detail })
afterEach(() => vi.unstubAllGlobals())

it('puts back what the log says', async () => {
  const sent: unknown[] = []
  const field = { name: 'size', label: 'Now', type: 'choice', mandatory: true, choices: [{ value: 's', label: 'S', active: true }, { value: 'l', label: 'L', active: true }] }
  vi.stubGlobal('fetch', async (url: string, { method, body }: RequestInit) => {
    if (method !== 'GET') sent.push([method, String(url).split('/tables/')[1], JSON.parse(body as string)])
    return new Response(JSON.stringify({ fields: [field] }), { headers: { 'Content-Type': 'application/json' } })
  })
  await undo(entry('table_created', { label: 'Thing' }))
  await undo(entry('table_changed', { old: { label: 'Before' } }))
  await undo(entry('form_changed', { old: null }))
  await undo(entry('rules_changed', { old: [{ action: 'read' }] }))
  await undo(entry('field_added', { field: 'size' }))
  await undo(entry('field_changed', { field: 'size', old: { ...field, label: 'Before', mandatory: false, choices: [{ value: 's', label: 'Small', active: true }] } }))
  expect(sent).toEqual([
    ['PATCH', 'thing', { hidden: true }],
    ['PATCH', 'thing', { label: 'Before' }],
    ['PUT', 'thing/form', { sections: [], hidden: [] }],
    ['PUT', 'thing/rules', { rules: [{ action: 'read' }] }],
    ['PATCH', 'thing/fields/size', { hidden: true, mandatory: false }],
    ['PATCH', 'thing/fields/size', { label: 'Before', mandatory: false, hidden: false, choices: [{ value: 's', label: 'Small', active: true }, { value: 'l', label: 'L', active: false }] }],
  ])
  expect(canUndo(entry('record_deleted', {}))).toBe(false)
})
