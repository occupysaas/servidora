import { call } from '../api/client'

export interface Column { name: string; sample: string[]; field?: string; match: boolean }
export interface Preview { rows: number; fields: { name: string; label: string; mandatory: boolean }[]; columns: Column[] }
export interface Part { rows: number; next: number; created: number; updated: number; failed: number; problems: { row: number; text: string }[] }
export interface File { table: string; format: 'csv' | 'json'; content: string }
export interface Choice { mapping: Record<string, string>; match: string[] }

export const previewImport = (file: File) => call<Preview>('POST', '/imports/preview', file)
/** Imports the rows from `from` on, as far as one request gets. With `check`, it only tries the first ones. */
export const runImport = (file: File, choice: Choice, from: number, check = false) => call<Part>('POST', '/imports/run', { ...file, ...choice, from, check })

/** The text of a file. Exports from some programs aren't in UTF-8. */
export function decode(data: ArrayBuffer) {
  try {
    return new TextDecoder('utf-8', { fatal: true }).decode(data)
  } catch {
    return new TextDecoder('windows-1252').decode(data)
  }
}
