import { call } from '../api/client'
import type { Rule } from '../approvals/api'
import type { Field } from '../records/api'

/** What an item asks. It has the same kinds as fields, without journals. */
export type Question = Pick<Field, 'name' | 'label' | 'type' | 'mandatory' | 'maxLength' | 'decimals' | 'table' | 'choices'> & { hint?: string }
export interface Summary { id: string; name: string; shortDescription: string; category: string }
export interface Item extends Summary { description: string; questions: Question[]; revision: number; manage: boolean; /** Only for people who manage the catalog. */ steps?: Step[]; stepsRevision?: number; approval?: Rule }
/** A task that opens after the one before it is closed. */
export interface Step { shortDescription: string; description?: string; group?: string; groupName?: string }
export interface Catalog {
  categories: { id: string; name: string; description: string; items: number }[]
  items: Summary[]
  total: number
  manage: boolean
}
export const getCatalog = (text: string, category: string, offset: number, signal?: AbortSignal) =>
  call<Catalog>('GET', `/catalog?${new URLSearchParams({ text, category, offset: String(offset) })}`, undefined, signal)
export const getItem = (id: string) => call<Item>('GET', `/catalog/${encodeURIComponent(id)}`)
/** With `revision`, it is refused with 409 if someone else changed them since. */
export const setQuestions = (id: string, questions: Question[], revision: number) => call<Pick<Item, 'questions' | 'revision'>>('PUT', `/catalog/${encodeURIComponent(id)}/questions`, { questions, revision })
export const setSteps = (id: string, steps: Step[], revision: number) => call<{ steps: Step[]; revision: number }>('PUT', `/catalog/${encodeURIComponent(id)}/steps`, { steps, revision })
