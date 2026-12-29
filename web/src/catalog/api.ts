import { call } from '../api/client'
import type { Field } from '../records/api'

/** What an item asks. It has the same kinds as fields, without journals. */
export type Question = Pick<Field, 'name' | 'label' | 'type' | 'mandatory' | 'maxLength' | 'decimals' | 'table' | 'choices'> & { hint?: string }
export interface Summary { id: string; name: string; shortDescription: string; category: string }
export interface Item extends Summary { description: string; questions: Question[]; manage: boolean }
export interface Catalog {
  categories: { id: string; name: string; description: string; items: number }[]
  items: Summary[]
  total: number
  manage: boolean
}
export const getCatalog = (text: string, category: string, offset: number, signal?: AbortSignal) =>
  call<Catalog>('GET', `/catalog?${new URLSearchParams({ text, category, offset: String(offset) })}`, undefined, signal)
export const getItem = (id: string) => call<Item>('GET', `/catalog/${encodeURIComponent(id)}`)
/** With `was`, it is refused with 409 if someone else changed them meanwhile. */
export const setQuestions = (id: string, questions: Question[], was?: Question[]) => call<{ questions: Question[] }>('PUT', `/catalog/${encodeURIComponent(id)}/questions`, { questions, was })
