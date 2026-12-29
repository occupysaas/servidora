import { expect, it } from 'vitest'
import { carry, start, toSend, wrong } from './answers'
import type { Question } from './api'

const ask = (type: Question['type'], more: Partial<Question> = {}): Question => ({ name: 'a', label: 'A', type, ...more })

it('says what is wrong with an answer', () => {
  expect(wrong(ask('text'), ' ')).toBeUndefined()
  expect(wrong(ask('text', { mandatory: true }), ' ')).toEqual(['record.missing'])
  expect(wrong(ask('text', { maxLength: 2 }), 'abc')).toEqual(['record.long', { max: 2 }])
  expect(wrong(ask('text', { maxLength: 2 }), '😀😀')).toBeUndefined()
  expect(wrong(ask('number'), '12.5')).toBeUndefined()
  expect(wrong(ask('number'), '12,5')).toEqual(['record.number'])
  expect(wrong(ask('date_time'), 'incomplete')).toEqual(['record.time'])
  expect(start([ask('yes_no'), { ...ask('text'), name: 'b' }])).toEqual({ a: 'false', b: '' })
})

it('keeps answers that still fit', () => {
  const size = (...values: string[]) => ask('choice', { name: 'size', choices: values.map((value) => ({ value, label: value, active: true })) })
  const before = [ask('text'), size('s', 'l'), { ...ask('reference', { table: 'sys_user' }), name: 'who' }]
  const answers = { a: 'Because', size: 'l', who: '1' }
  expect(carry(before, [ask('text', { label: 'Why?' }), size('s'), { ...ask('reference', { table: 'task' }), name: 'who' }, { ...ask('yes_no'), name: 'new' }], answers)).toEqual({ a: 'Because', size: '', who: '', new: 'false' })
})

it('sends times in UTC', () => {
  const local = '2026-12-31T13:45'
  expect(toSend([ask('date_time'), { ...ask('text'), name: 'b' }], { a: local, b: ' x ' })).toEqual({ a: new Date(local).toISOString().slice(0, 19).replace('T', ' '), b: 'x' })
})
