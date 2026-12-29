import { toUTC } from '../records/fields'
import type { Question } from './api'

/** Answers while someone types, by the name of the question. */
export type Answers = Record<string, string>
export const start = (questions: readonly Question[]): Answers =>
  Object.fromEntries(questions.map((q) => [q.name, q.type === 'yes_no' ? 'false' : '']))

/** Says what is wrong with an answer, as the key of a message with its values. */
export function wrong(q: Question, answer = ''): [key: string, values?: Record<string, unknown>] | undefined {
  const value = answer.trim()
  if (!value) return q.mandatory ? ['record.missing'] : undefined
  if (q.type === 'number' && !/^-?(\d+(\.\d*)?|\.\d+)$/.test(value)) return ['record.number']
  if (q.type === 'date_time' && !toUTC(value)) return ['record.time']
  if (q.type === 'text' && [...value].length > (q.maxLength ?? 255)) return ['record.long', { max: q.maxLength ?? 255 }]
}
