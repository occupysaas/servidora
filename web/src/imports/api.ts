import { call } from '../api/client'

export interface FieldOption {
  name: string
  label: string
  type: string
  mandatory: boolean
}

export interface PreviewResult {
  table: string
  headers: string[]
  fields: FieldOption[]
  suggested_mapping: Record<string, string>
  suggested_match: string
  total_rows: number
  preview_rows: Record<string, string>[]
}

export interface RunResult {
  table: string
  created: number
  updated: number
  skipped: number
  errors?: string[]
}

export const previewImport = (table: string, format: 'csv' | 'json', content: string) =>
  call<PreviewResult>('POST', '/imports/preview', { table, format, content })

export const runImport = (
  table: string,
  format: 'csv' | 'json',
  content: string,
  mapping: Record<string, string>,
  match_column: string,
) => call<RunResult>('POST', '/imports/run', { table, format, content, mapping, match_column })
