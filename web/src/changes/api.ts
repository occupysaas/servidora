import { call, type Reply } from '../api/client'
import type { Rule, State } from '../approvals/api'
import { getRecords, type Row } from '../records/api'
import { readUTC } from '../records/fields'

export interface Clash { id: string; number: string; name: string; state: string; start: string; end: string; same: boolean }
/** What goes with a change besides its fields. */
export interface Change {
  state: string
  next: { state: string; label: string }[]
  approvals: { name: string; state: State; reason?: string }[]
  tasks: { id: string; number: string; name: string; state: string; active: boolean }[]
  moreTasks: boolean
  clashes: Clash[]
  more: boolean
}
export interface Planned { id: string; number: string; name: string; state: string; start: Date; end: Date }

export const getChange = (id: string) => call<Change>('GET', `/changes/${encodeURIComponent(id)}`)
export const getSettings = () => call<{ authorize: Rule | null }>('GET', '/change-settings')
export async function setSettings(authorize: Rule | null): Promise<Reply<{ rule: Rule | null }>> {
  const { data, ...rest } = await call<{ authorize: Rule | null }>('PUT', '/change-settings', { authorize })
  return { ...rest, data: data && { rule: data.authorize } }
}

const stamp = (at: Date) => at.toISOString().slice(0, 19).replace('T', ' ')
export const most = 1000
/** Changes that take place at any time between two moments. */
export async function getPlanned(from: Date, to: Date, signal?: AbortSignal): Promise<Reply<Planned[]>> {
  const { data, ...rest } = await getRecords('change_request', {
    query: `start_date<${stamp(to)}^end_date>${stamp(from)}^state!=4^ORDERBYstart_date`,
    fields: ['sys_id', 'number', 'short_description', 'state', 'start_date', 'end_date'], limit: most, offset: 0,
  }, signal)
  const at = (row: Row, name: string) => readUTC(row[name]?.value ?? '')
  return { ...rest, data: data?.map((row) => ({
    id: row.sys_id!.value, number: row.number?.value ?? '', name: row.short_description?.value ?? '', state: row.state?.display_value ?? '', start: at(row, 'start_date'), end: at(row, 'end_date'),
  })) }
}
