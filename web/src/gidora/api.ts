import { call } from '../api/client'

export interface GidoraSettings {
  configured: boolean
  baseUrl: string
  email: string
  hasToken: boolean
  defaultProject: string
  defaultIssueType: string
  hasWebhookSecret: boolean
  webhookUrl: string
  updatedAt?: string
  updatedBy?: string
}

export interface GidoraSettingsInput {
  baseUrl: string
  email: string
  apiToken?: string
  defaultProject?: string
  defaultIssueType?: string
  webhookSecret?: string
  clearWebhookSecret?: boolean
}

export interface GidoraProject {
  id: string
  key: string
  name: string
}

export interface GidoraIssueType {
  id: string
  name: string
}

export interface GidoraIssue {
  id: string
  table: string
  recordId: string
  issueId: string
  issueKey: string
  projectKey: string
  issueType: string
  summary: string
  statusName: string
  statusCategory: string
  priorityName: string
  resolutionName: string
  issueUrl: string
  deletedInGidora: boolean
  createdBy: string
  createdAt: string
  syncedAt: string
}

export interface RecordGidoraIssues {
  configured: boolean
  canCreate: boolean
  canUnlink: boolean
  defaultProject: string
  defaultIssueType: string
  issues: GidoraIssue[]
}

export const getGidoraSettings = () => call<GidoraSettings>('GET', '/gidora/settings')
export const saveGidoraSettings = (input: GidoraSettingsInput) => call<GidoraSettings>('PUT', '/gidora/settings', input)
export const deleteGidoraSettings = () => call<void>('DELETE', '/gidora/settings')
export const testGidoraConnection = (input: { baseUrl?: string; email?: string; apiToken?: string }) =>
  call<{ ok: boolean; accountId: string; displayName: string; emailAddress: string }>('POST', '/gidora/test', input)

export const getGidoraProjects = () => call<{ projects: GidoraProject[] }>('GET', '/gidora/projects')
export const getGidoraIssueTypes = (projectKey: string) =>
  call<{ issueTypes: GidoraIssueType[] }>('GET', `/gidora/projects/${encodeURIComponent(projectKey)}/issue-types`)

export const getRecordGidoraIssues = (table: string, id: string) =>
  call<RecordGidoraIssues>('GET', `/gidora/records/${encodeURIComponent(table)}/${encodeURIComponent(id)}/issues`)
export const createRecordGidoraIssue = (
  table: string,
  id: string,
  input: { projectKey: string; issueType: string; summary: string; description: string },
) => call<GidoraIssue>('POST', `/gidora/records/${encodeURIComponent(table)}/${encodeURIComponent(id)}/issues`, input)
export const syncGidoraIssue = (id: string) => call<GidoraIssue>('POST', `/gidora/issues/${encodeURIComponent(id)}/sync`)
export const unlinkGidoraIssue = (id: string) => call<void>('DELETE', `/gidora/issues/${encodeURIComponent(id)}`)

/** Returns the URL only when it uses http or https, preventing javascript: or other unsafe links. */
export function safeLink(raw: string): string | undefined {
  try {
    const parsed = new URL(raw)
    if (parsed.protocol === 'http:' || parsed.protocol === 'https:') return parsed.toString()
  } catch {
    return undefined
  }
  return undefined
}

/** Styling classes for a Gidora issue status badge using Servidora's light/dark theme tokens. */
export function statusTone(category: string, deleted: boolean): string {
  if (deleted || category === 'deleted') return 'border-accent bg-accent-soft text-accent'
  if (category === 'done') return 'border-selected-rule bg-selected text-selected-ink'
  if (category === 'indeterminate') return 'border-rule bg-bg text-ink'
  return 'border-hair bg-tag text-muted'
}
