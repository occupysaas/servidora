import { call } from '../api/client'

export type UnknownSenderPolicy = 'reject' | 'create_user' | 'guest_incident'

export interface EmailSettings {
  enabled: boolean
  replyTo: string
  unknownSender: UnknownSenderPolicy
  allowedDomains: string[]
  /** The mail server that checks senders. */
  verifiedBy: string
  notifyOnCreate: boolean
  notifyOnComment: boolean
  notifyOnAssign: boolean
  notifyOnResolve: boolean
}

export interface EmailSettingsResponse {
  settings: EmailSettings
  hasInboundToken: boolean
  smtpConfigured: boolean
  smtpFrom: string
  smtpServer: string
}

export interface EmailTemplate {
  event: string
  name: string
  enabled: boolean
  subject: string
  body: string
  updatedAt: string
  updatedBy: string
}

export interface EmailTemplateUpdate {
  name: string
  enabled: boolean
  subject: string
  body: string
}

export interface EmailTemplatesResponse {
  templates: EmailTemplate[]
  placeholders: string[]
}

export interface InboundLogEntry {
  id: number
  messageId: string
  sender: string
  recipient: string
  subject: string
  action: string
  reason: string
  recordId?: string
  table?: string
  attachments: number
  at: string
}

export interface OutboundLogEntry {
  id: number
  event: string
  recipient: string
  subject: string
  status: string
  lastError?: string
  tries: number
  recordId?: string
  table?: string
  at: string
  sentAt?: string
}

export const getEmailSettings = () => call<EmailSettingsResponse>('GET', '/email/settings')
export const saveEmailSettings = (settings: EmailSettings) => call<EmailSettingsResponse>('PUT', '/email/settings', settings)
export const rotateInboundToken = () => call<{ token: string }>('POST', '/email/token')
export const revokeInboundToken = () => call<void>('DELETE', '/email/token')
export const listEmailTemplates = () => call<EmailTemplatesResponse>('GET', '/email/templates')
export const saveEmailTemplate = (event: string, update: EmailTemplateUpdate) =>
  call<EmailTemplate>('PUT', `/email/templates/${encodeURIComponent(event)}`, update)
export const listInboundLog = (before?: number) =>
  call<{ entries: InboundLogEntry[]; more: boolean; kind: 'inbound' }>('GET', `/email/log?kind=inbound${before === undefined ? '' : `&before=${before}`}`)
export const listOutboundLog = (before?: number) =>
  call<{ entries: OutboundLogEntry[]; more: boolean; kind: 'outbound' }>('GET', `/email/log?kind=outbound${before === undefined ? '' : `&before=${before}`}`)

/** Splits comma- or newline-separated domain names, deduplicated and lowercased. */
export function parseDomains(raw: string): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of raw.split(/[\s,]+/)) {
    const clean = part.trim().toLowerCase()
    if (clean && !seen.has(clean)) {
      seen.add(clean)
      out.push(clean)
    }
  }
  return out
}

export const formatDomains = (domains: readonly string[]) => domains.join('\n')

const domainPattern = /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$/

export const isValidDomain = (domain: string) => domain.length <= 253 && domainPattern.test(domain)
