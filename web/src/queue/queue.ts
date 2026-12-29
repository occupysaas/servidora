import { getRecord, getRecords, saveRecord } from '../records/api'
import { join, type Sort } from '../records/query'

export const views = ['mine', 'groups', 'overdue'] as const
export type View = (typeof views)[number]

const me = 'assigned_to=javascript:gs.getUserID()'
const groups = 'assignment_groupINjavascript:gs.getUser().getMyGroups()'

/** What a view shows. Only open tasks are work. */
export function filterOf(view: View, now: Date) {
  const time = now.toISOString().slice(0, 19).replace('T', ' ')
  return ['active=true', ...{ mine: [me], groups: [groups], overdue: [`due_date<${time}`, me, `OR${groups}`] }[view]].join('^')
}

/** The most urgent first, then what is due first, then what waits longest. */
export const usual: readonly Sort[] = [{ field: 'priority', descending: false }, { field: 'due_date', descending: false }, { field: 'opened_at', descending: false }]

export const columns = ['number', 'short_description', 'priority', 'due_date', 'assignment_group', 'assigned_to']

export async function count(view: View, now: Date, signal?: AbortSignal) {
  const { data, total } = await getRecords('task', { query: join(filterOf(view, now), []), fields: ['sys_id'], limit: 1, offset: 0 }, signal)
  return data ? (total ?? data.length) : undefined
}

/** Gives a task to someone, unless another person got it since `before` was
 * read. Then it answers with `taken`, or with `gone` if the task was closed or
 * deleted. */
export async function assign(table: string, id: string, before: string, values: Record<string, string>) {
  const { data, error, status } = await getRecord(table, id)
  if (status === 404 || data?.active?.value === 'false') return { gone: true }
  if (!data) return { error }
  const has = data.assigned_to
  if (has && has.value !== before) return { taken: has.display_value || '–' }
  const reply = await saveRecord(table, id, values)
  return { done: reply.ok, error: reply.error }
}
