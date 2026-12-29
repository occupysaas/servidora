import { call, upload } from '../api/client'

export interface JournalEntry {
  id: number
  field: string
  label: string
  internal: boolean
  body: string
  at: string
  by: string
  byName: string
}

export interface JournalField {
  name: string
  label: string
  internal: boolean
  write: boolean
}

export interface JournalPage {
  entries: JournalEntry[]
  fields: JournalField[]
  more: boolean
}

export interface Attachment {
  id: string
  fileName: string
  contentType: string
  size: number
  sha256: string
  internal: boolean
  at: string
  by: string
  byName: string
  canDelete: boolean
}

export interface AttachmentList {
  files: Attachment[]
  canUpload: boolean
  canUploadInternal: boolean
  maxBytes: number
}

const recordPath = (table: string, id: string, rest: string) =>
  `/records/${encodeURIComponent(table)}/${encodeURIComponent(id)}${rest}`

export function getJournal(table: string, id: string, options: { field?: string; before?: number } = {}) {
  const params = new URLSearchParams()
  if (options.field) params.set('field', options.field)
  if (options.before !== undefined) params.set('before', String(options.before))
  const qs = params.toString()
  return call<JournalPage>('GET', recordPath(table, id, `/journal${qs ? `?${qs}` : ''}`))
}

export const addJournalEntry = (table: string, id: string, field: string, body: string) =>
  call<JournalEntry>('POST', recordPath(table, id, '/journal'), { field, body })

export const getFiles = (table: string, id: string) =>
  call<AttachmentList>('GET', recordPath(table, id, '/files'))

export function uploadFile(table: string, id: string, file: File, internal: boolean) {
  const form = new FormData()
  form.append('file', file, file.name)
  if (internal) form.append('internal', 'true')
  return upload<Attachment>(recordPath(table, id, '/files'), form)
}

export const fileDownloadURL = (table: string, id: string, fileId: string) =>
  `/api/servidora/1${recordPath(table, id, `/files/${encodeURIComponent(fileId)}`)}`

export const deleteFile = (table: string, id: string, fileId: string) =>
  call<void>('DELETE', recordPath(table, id, `/files/${encodeURIComponent(fileId)}`))

/** Picks the safest default writable journal field: internal work notes when available, else the first writable field. */
export function defaultJournalField(fields: readonly JournalField[]): string {
  const writable = fields.filter((f) => f.write)
  return (writable.find((f) => f.internal) ?? writable[0])?.name ?? ''
}

/** Formats a byte count into a short human-readable string. */
export function formatSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  if (bytes < 1024) return `${Math.trunc(bytes)} B`
  const kb = bytes / 1024
  if (kb < 1024) return `${kb < 10 ? kb.toFixed(1) : Math.round(kb)} KB`
  const mb = kb / 1024
  return `${mb < 10 ? mb.toFixed(1) : Math.round(mb)} MB`
}

export type FileValidationError = '' | 'missing' | 'empty' | 'large' | 'name'

/** Validates a selected file on the client before uploading. */
export function validateFileChoice(file: Pick<File, 'name' | 'size'> | undefined, maxBytes: number): FileValidationError {
  if (!file) return 'missing'
  const name = file.name.trim()
  if (!name || name === '.' || name === '..' || name.includes('/') || name.includes('\\') || name.includes('..') || [...name].length > 255) {
    return 'name'
  }
  if (file.size <= 0) return 'empty'
  if (file.size > maxBytes) return 'large'
  return ''
}
