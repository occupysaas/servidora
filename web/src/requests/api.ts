import { call } from '../api/client'
import type { State } from '../approvals/api'
import type { FieldType } from '../records/api'

export interface Line { id: string; number: string; shortDescription: string; state: string; active: boolean; openedAt: string }
export interface Answer { name: string; label: string; type: FieldType; value: string; shown?: string }
export interface Task { id: string; number: string; shortDescription: string; state: string; active: boolean }
export interface RequestItem { id: string; number: string; name: string; state: string; active: boolean; answers: Answer[]; tasks: Task[]; upcoming: string[]; approvals: { name: string; state: State; reason?: string }[] }
export interface Request extends Line { openedBy: string; requestedFor: string; items: RequestItem[]; /** Whether the person can open the tasks. */ agent: boolean }
export interface Wanted { item: string; answers: Record<string, string> }

export const getRequests = (offset: number, signal?: AbortSignal) => call<{ requests: Line[]; total: number }>('GET', `/requests?offset=${offset}`, undefined, signal)
/** Finds a request by its own ID or by that of one of its items or tasks. */
export const getRequest = (id: string) => call<Request>('GET', `/requests/${encodeURIComponent(id)}`)
export const sendRequest = (items: Wanted[], person?: string) => call<{ id: string; number: string }>('POST', '/requests', { items, ...(person ? { for: person } : {}) })
