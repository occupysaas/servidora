import { expect, it } from 'vitest'
import { start, wrong } from './answers'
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
