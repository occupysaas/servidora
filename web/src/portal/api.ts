import { call } from '../api/client'

export interface PortalBranding {
  name: string
  logo: string
  color: string
  knowledgeUrl: string
}

export interface PortalChoice {
  value: string
  label: string
}

export interface PortalIncidentForm {
  categories: PortalChoice[]
  urgencies: PortalChoice[]
  defaultCategory: string
  defaultUrgency: string
}

export interface PortalHome {
  openTickets: number
  waitingApprovals: number
  canReportProblem: boolean
  knowledgeUrl: string
  incidentForm: PortalIncidentForm
}

export type TicketKind = 'incident' | 'request'

export interface PortalTicket {
  kind: TicketKind
  id: string
  number: string
  shortDescription: string
  state: string
  active: boolean
  category: string
  priority: string
  openedAt: string
  updatedAt: string
}

export interface PortalTicketList {
  tickets: PortalTicket[]
  total: number
  openCount: number
  closedCount: number
}

export interface PortalIncident {
  id: string
  number: string
  shortDescription: string
  description: string
  state: string
  stateValue: string
  active: boolean
  category: string
  urgency: string
  priority: string
  caller: string
  openedBy: string
  openedAt: string
  updatedAt: string
  resolvedAt: string | null
  closedAt: string | null
  closeCode: string
  closeNotes: string
}

export interface NewPortalIncident {
  shortDescription: string
  description: string
  category: string
  urgency: string
}

export const getPortalBranding = (signal?: AbortSignal) =>
  call<PortalBranding>('GET', '/portal/branding', undefined, signal)

export const getPortalHome = (signal?: AbortSignal) =>
  call<PortalHome>('GET', '/portal/home', undefined, signal)

export function getPortalTickets(
  options: { kind?: TicketKind | ''; status?: 'open' | 'closed' | ''; text?: string; offset?: number } = {},
  signal?: AbortSignal,
) {
  const params = new URLSearchParams()
  if (options.kind) params.set('kind', options.kind)
  if (options.status) params.set('status', options.status)
  if (options.text) params.set('text', options.text)
  if (options.offset) params.set('offset', String(options.offset))
  const qs = params.toString()
  return call<PortalTicketList>('GET', `/portal/tickets${qs ? `?${qs}` : ''}`, undefined, signal)
}

export const createPortalIncident = (incident: NewPortalIncident) =>
  call<{ id: string; number: string }>('POST', '/portal/incidents', incident)

export const getPortalIncident = (id: string, signal?: AbortSignal) =>
  call<PortalIncident>('GET', `/portal/incidents/${encodeURIComponent(id)}`, undefined, signal)

const ticketPattern = /^(incident|request)\/([0-9a-f]{32})$/
const hexColorPattern = /^#[0-9a-fA-F]{6}$/

/** Parses a URL `open` parameter like `incident/<32-hex>` or `request/<32-hex>`. */
export function parseTicketKey(raw: string): { kind: TicketKind; id: string } | undefined {
  const match = ticketPattern.exec(raw)
  if (!match) return undefined
  return { kind: match[1] as TicketKind, id: match[2]! }
}

export const formatTicketKey = (kind: TicketKind, id: string) => `${kind}/${id}`

/** Validates a problem report draft before sending it to the server. */
export function validateIncidentDraft(draft: Pick<NewPortalIncident, 'shortDescription' | 'description'>): {
  shortDescription?: 'missing' | 'long'
  description?: 'long'
} {
  const problems: { shortDescription?: 'missing' | 'long'; description?: 'long' } = {}
  const summary = draft.shortDescription.trim()
  if (!summary) problems.shortDescription = 'missing'
  else if ([...summary].length > 255) problems.shortDescription = 'long'
  if ([...draft.description.trim()].length > 32000) problems.description = 'long'
  return problems
}

/** Returns a safe 6-digit hex colour or an empty string. */
export function safeBrandColor(raw: string | undefined): string {
  const trimmed = (raw ?? '').trim()
  return hexColorPattern.test(trimmed) ? trimmed : ''
}
