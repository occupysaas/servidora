import { toUTC } from '../records/fields'
import type { Question } from './api'

/** Answers while someone types, by the name of the question. */
export type Answers = Record<string, string>
export const start = (questions: readonly Question[]): Answers =>
  Object.fromEntries(questions.map((q) => [q.name, q.type === 'yes_no' ? 'false' : '']))

/** The answers after the questions changed. What still fits stays. */
export function carry(before: readonly Question[], now: readonly Question[], answers: Answers): Answers {
  const old = new Map(before.map((q) => [q.name, q]))
  const kept = now.filter((q) => {
    const was = old.get(q.name)
    return was && was.type === q.type && was.table === q.table && (q.type !== 'choice' || q.choices?.some((c) => c.active && c.value === answers[q.name]))
  })
  return { ...start(now), ...Object.fromEntries(kept.map((q) => [q.name, answers[q.name] ?? ''])) }
}

/** Answers as the server takes them. Times are in UTC there. */
export const toSend = (questions: readonly Question[], answers: Answers): Answers =>
  Object.fromEntries(questions.map((q) => [q.name, q.type === 'date_time' ? toUTC(answers[q.name] ?? '') : (answers[q.name] ?? '').trim()]))

/** Says what is wrong with an answer, as the key of a message with its values. */
export function wrong(q: Question, answer = ''): [key: string, values?: Record<string, unknown>] | undefined {
  const value = answer.trim()
  if (!value) return q.mandatory ? ['record.missing'] : undefined
  if (q.type === 'number' && !/^-?(\d+(\.\d*)?|\.\d+)$/.test(value)) return ['record.number']
  if (q.type === 'date_time' && !toUTC(value)) return ['record.time']
  if (q.type === 'text' && [...value].length > (q.maxLength ?? 255)) return ['record.long', { max: q.maxLength ?? 255 }]
}
