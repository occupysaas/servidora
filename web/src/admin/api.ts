import { call } from '../api/client'
import type { Choice, Search } from '../ui/search'
import { findRecords, type Field } from '../records/api'

// Operations for administrators: tables, their fields, forms and access rules.
export type Own = Field & { mandatory: boolean; hidden?: boolean }
export interface Section { label: string; fields: string[] }
export interface Arrangement { sections: Section[]; hidden: string[] }
export interface Table {
  name: string
  label: string
  extends?: string
  numberPrefix?: string
  hidden?: boolean
  /** How this table's own form is arranged, if someone did. */
  form?: Arrangement
  fields: Own[]
}
export interface Summary { name: string; label: string; extends?: string; hidden?: boolean; fields: number }
export type Action = 'read' | 'create' | 'write' | 'delete'
export interface Rule { action: Action; field?: string; role?: string; roleId?: string; condition?: string }

const at = (table: string, rest = '') => `/tables/${encodeURIComponent(table)}${rest}`
/** With `family`, only that table and those that extend it. */
export const listTables = (search: string, offset: number, limit: number, signal?: AbortSignal, family = '') =>
  call<{ tables: Summary[]; total: number }>('GET', `/tables?${new URLSearchParams({ search, offset: String(offset), limit: String(limit), ...(family && { extends: family }) })}`, undefined, signal)
export const getTable = (name: string) => call<Table>('GET', at(name))
export const createTable = (table: { name: string; label: string; extends?: string; numberPrefix?: string; fields: Partial<Field>[] }) => call<Table>('POST', '/tables', table)
export const changeTable = (name: string, change: { label?: string; hidden?: boolean }) => call<Table>('PATCH', at(name), change)
export const addField = (table: string, field: Partial<Own>) => call<Table>('POST', at(table, '/fields'), field)
export const changeField = (table: string, field: string, change: Partial<Pick<Own, 'label' | 'mandatory' | 'hidden' | 'maxLength' | 'choices'>>) =>
  call<Table>('PATCH', at(table, `/fields/${encodeURIComponent(field)}`), change)
export const setForm = (table: string, form: Arrangement) => call<Table>('PUT', at(table, '/form'), form)
export const getRules = (table: string) => call<{ rules: Rule[] }>('GET', at(table, '/rules'))
/** With `was`, it is refused with 409 if someone else changed them meanwhile. */
export const setRules = (table: string, rules: Rule[], was?: Rule[]) => call<{ rules: Rule[] }>('PUT', at(table, '/rules'), { rules, was })
/** What happens when a record is saved. */
export interface SaveRule { name: string; when: 'create' | 'update' | 'both'; condition?: string; action: 'require' | 'default' | 'set'; field: string; value?: string; active: boolean }
export const setSaveRules = (table: string, rules: SaveRule[], was?: SaveRule[]) => call<{ rules: SaveRule[] }>('PUT', at(table, '/save-rules'), { rules, was })

/** Who gets a task that nobody has. The first active one that fits counts. */
export interface AssignmentRule { name: string; condition?: string; group?: string; person?: string; active: boolean }
/** The names are those of the groups and people, by ID. */
export interface AssignmentRules { rules: AssignmentRule[]; names: Record<string, string> }
export const getAssignmentRules = (table: string) => call<AssignmentRules>('GET', at(table, '/assignment-rules'))
export const setAssignmentRules = (table: string, rules: AssignmentRule[], was?: AssignmentRule[]) => call<AssignmentRules>('PUT', at(table, '/assignment-rules'), { rules, was })

const findIn = (family: string): Search => async (text, signal) => {
  const { data } = await listTables(text, 0, 20, signal, family)
  if (!data) throw new Error()
  return { options: data.tables.map(({ name, label }): Choice => ({ value: name, label: `${label} (${name})` })), more: data.total > 20 }
}
export const findTables = findIn('')
export const findTaskTables = findIn('task')
/** Finds roles. Rules name them, so the value is the name. */
export const findRoles: Search = async (text, signal) => {
  const { options, more } = await findRecords('sys_user_role')(text, signal)
  return { options: options.map(({ label }) => ({ value: label, label })), more }
}

/** A name for programs, made from what people read: "Due date" is due_date. */
export const nameFor = (label: string) =>
  label.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase().replaceAll('ß', 'ss').replace(/[^a-z0-9]+/g, '_').replace(/^[^a-z]+|_+$/g, '').slice(0, 80)
