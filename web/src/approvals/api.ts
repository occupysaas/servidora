import { call, type Reply } from '../api/client'
import type { FieldType } from '../records/api'

export type State = 'requested' | 'approved' | 'rejected' | 'cancelled'
/** Message keys of the states. */
export const stateNames: Record<State, string> = { requested: 'approval.state.requested', approved: 'approval.state.approved', rejected: 'approval.state.rejected', cancelled: 'approval.state.cancelled' }
export interface Line { id: string; number: string; name: string; openedBy: string; approver: string; state: State; askedAt: string }
export interface Fact { label: string; type: FieldType; value: string; shown?: string }
export interface Approval extends Line {
  subject: { number: string; name: string; openedBy: string; requestedFor: string; facts: Fact[] }
  reason: string
  decidedBy: string
  canAnswer: boolean
}
/** Who approves an item. For a manager, `id` is the group that is asked if there is none. */
export interface Rule { who: 'manager' | 'person' | 'group'; id?: string; name?: string; everyone?: boolean }
export interface Absence { deputy: string; deputyName: string; /** The last day. */ until: string | null }

/** An answer without content, as one that says that it worked. */
const worked = async (reply: Promise<Reply<unknown>>): Promise<Reply<true>> => {
  const { ok, status, error } = await reply
  return { ok, status, error, data: ok ? true : undefined }
}
export const getApprovals = (answered: boolean, offset: number, signal?: AbortSignal) => call<{ approvals: Line[]; total: number }>('GET', `/approvals?answered=${answered}&offset=${offset}`, undefined, signal)
export const getApproval = (id: string) => call<Approval>('GET', `/approvals/${encodeURIComponent(id)}`)
export const answerApproval = (id: string, approve: boolean, reason: string) => worked(call('POST', `/approvals/${encodeURIComponent(id)}`, { approve, reason }))
/** Reads what a link from an email is about. The token goes in the body, so it is in no log. */
export const getLink = (token: string) => call<Approval>('POST', '/approval-link', { token })
export const answerLink = (token: string, approve: boolean, reason: string) => worked(call('POST', '/approval-link/answer', { token, approve, reason }))
/** Keeps who approves an item of the catalog. */
export async function setRule(item: string, approval: Rule | null): Promise<Reply<{ rule: Rule | null }>> {
  const { data, ...rest } = await call<{ approval: Rule | null }>('PUT', `/catalog/${encodeURIComponent(item)}/approval`, { approval })
  return { ...rest, data: data && { rule: data.approval } }
}
export const getAbsence = () => call<Absence>('GET', '/absence')
export const setAbsence = (deputy: string, until: string | null) => call<Absence>('PUT', '/absence', { deputy, deputyName: '', until })
