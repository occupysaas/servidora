import { expect, it } from 'vitest'
import type { Field } from './api'
import { join, read, split, write } from './query'

const fields: Field[] = [
  { name: 'number', label: 'Number', type: 'text' },
  { name: 'active', label: 'Active', type: 'yes_no' },
  { name: 'opened', label: 'Opened', type: 'date_time' },
  { name: 'cost', label: 'Cost', type: 'number' },
  { name: 'assigned_to', label: 'Assigned to', type: 'reference', table: 'sys_user' },
  { name: 'assignment_group', label: 'Group', type: 'reference', table: 'sys_user_group' },
]

it('reads what it writes', () => {
  for (const filter of [
    '', 'active=true', 'numberLIKETASK=1^cost>=5^cost<=9', 'numberISEMPTY', 'opened>=2026-12-28 12:30:45', 'opened<=2026-12-28T12:00:00Z', 'numberISNOTEMPTY^number!=x^numberSTARTSWITHT',
    'active=true^assigned_to=javascript:gs.getUserID()', 'assignment_groupINjavascript:gs.getUser().getMyGroups()', 'assigned_to=0123456789abcdef0123456789abcdef',
  ]) expect(write(read(filter, fields)!)).toBe(filter)
  expect(read('assigned_to=javascript:gs.getUserID()', fields)).toEqual([{ field: 'assigned_to', test: 'me', value: '' }])
})

it('leaves alone what the dialog could not show whole', () => {
  for (const filter of [
    'active=true^ORcost=1', 'active=true^NQcost=1', 'nothing=1', 'assigned_to.name=Mei', 'costBETWEEN1@2', 'cost<5', 'opened>=soon', 'number=', 'cost=javascript:x', 'numberIN1,2',
  ]) expect(read(filter, fields), filter).toBeUndefined()
})

it('keeps the order apart from the filter', () => {
  expect(split('active=true^ORDERBYDESCcost^number=1')).toEqual({ filter: 'active=true^number=1', sorts: [{ field: 'cost', descending: true }] })
  expect(split('ORDERBYcost')).toEqual({ filter: '', sorts: [{ field: 'cost', descending: false }] })
  expect(split('')).toEqual({ filter: '', sorts: [] })
  expect(join('active=true', [{ field: 'cost', descending: true }])).toBe('active=true^ORDERBYDESCcost')
  expect(join('')).toBe('')
  const several = 'active=true^ORDERBYnumber^ORDERBYDESCcost'
  const { filter, sorts } = split(several)
  expect(join(filter, sorts)).toBe(several)
})

it('can not be talked into another condition by a value', () => {
  expect(write([{ field: 'number', test: 'is', value: 'x^NQactive=true' }])).toBe('number=xNQactive=true')
})
