import { call, type Reply } from '../api/client'
import type { Search } from '../ui/search'

export type FieldType = 'text' | 'number' | 'date' | 'date_time' | 'yes_no' | 'choice' | 'reference' | 'journal'

export interface Field {
  name: string
  label: string
  type: FieldType
  mandatory?: boolean
  maxLength?: number
  decimals?: number
  /** The table that a reference points to. */
  table?: string
  choices?: { value: string; label: string; active: boolean }[]
  /** The value of a new record. "now" and "me" are filled in by the server. */
  default?: string
  write?: boolean
  /** For a journal: only some roles read it. */
  internal?: boolean
}

export interface SavedList {
  id: string
  name: string
  query: string
  columns: string[]
  shared: boolean
}

export interface Related {
  table: string
  label: string
  field: string
  fieldLabel: string
}

/** What the person can see and do in a table. */
export interface Form {
  name: string
  label: string
  title?: string
  create: boolean
  /** New records get a number by themselves. */
  numbers: boolean
  fields: Field[]
  /** The parts of the form. Fields that aren't in any are for lists and filters. */
  sections: { label: string; fields: string[] }[]
  /** Fields that an administrator has hidden. Lists leave them out. */
  hidden: string[]
  related: Related[]
  lists: SavedList[]
}

export interface Cell {
  value: string
  display_value: string
}
export type Row = Record<string, Cell | undefined>

export interface Actions {
  table: string
  /** The tables that its table extends. */
  extends: string[]
  title: string
  write: boolean
  delete: boolean
}

const own = (table: string, rest = '') => `/records/${encodeURIComponent(table)}${rest}`
// The API that programs use too. "all" gives what is stored and what people see.
const shared = (table: string, id = '') => `/api/now/table/${encodeURIComponent(table)}${id && `/${id}`}`
const shown = { sysparm_display_value: 'all', sysparm_exclude_reference_link: 'true' }

export const getTables = () => call<{ tables: { name: string; label: string }[] }>('GET', '/records')
export const getForm = (table: string) => call<Form>('GET', own(table))
export interface RecordChange {
  version: number
  at: string
  by: string
  fields: { field: string; label: string; old: { value: string; display: string }; new: { value: string; display: string } }[]
}
export const getHistory = (table: string, id: string, before?: number) =>
  call<{ changes: RecordChange[]; more: boolean }>('GET', own(table, `/${id}/history${before === undefined ? '' : `?before=${before}`}`))
export const getActions = (table: string, id: string) => call<Actions>('GET', own(table, `/${id}`))

async function result<T>(reply: Promise<Reply<{ result: T }>>): Promise<Reply<T>> {
  const { data, ...rest } = await reply
  return { ...rest, data: data?.result }
}

export function getRecords(table: string, page: { query: string; fields: string[]; limit: number; offset: number }, signal?: AbortSignal) {
  const params = new URLSearchParams({
    ...shown, sysparm_query: page.query, sysparm_fields: page.fields.join(), sysparm_limit: String(page.limit), sysparm_offset: String(page.offset),
  })
  return result<Row[]>(call('GET', `${shared(table)}?${params}`, undefined, signal))
}
export const getRecord = (table: string, id: string) => result<Row>(call('GET', `${shared(table, id)}?${new URLSearchParams(shown)}`))
export const saveRecord = (table: string, id: string | undefined, values: Record<string, string>) =>
  result<{ sys_id: string }>(call(id ? 'PATCH' : 'POST', `${shared(table, id)}?sysparm_fields=sys_id`, values))
export const deleteRecord = (table: string, id: string) => call('DELETE', shared(table, id))

export const saveList = (table: string, { id, ...list }: Omit<SavedList, 'id'> & { id?: string }) =>
  call<SavedList>(id ? 'PUT' : 'POST', own(table, id ? `/lists/${id}` : '/lists'), list)
export const deleteList = (table: string, id: string) => call('DELETE', own(table, `/lists/${id}`))

/** Finds records of a table by a part of their name. */
export const findRecords = (table: string): Search => async (text, signal) => {
  const { data } = await call<{ records: { id: string; title: string }[]; more: boolean }>('GET', own(table, `/search?${new URLSearchParams({ text })}`), undefined, signal)
  if (!data) throw new Error()
  return { options: data.records.map(({ id, title }) => ({ value: id, label: title })), more: data.more }
}
