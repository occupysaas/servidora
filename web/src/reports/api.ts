import { call } from '../api/client'

export type ChartType = 'number' | 'bar' | 'line' | 'donut' | 'table'
export type AggregateKind = 'count' | 'sum' | 'avg' | 'min' | 'max' | 'percent'
export type BucketKind = 'value' | 'day' | 'week' | 'month' | 'age'
export type SortKind = 'value_desc' | 'value_asc' | 'label_asc' | 'label_desc'

export interface Report {
  id?: string
  name: string
  description?: string
  table: string
  tableLabel?: string
  query?: string
  chartType: ChartType
  aggregate: AggregateKind
  groupBy?: string
  bucket: BucketKind
  metricField?: string
  targetQuery?: string
  sort: SortKind
  limit: number
  shared: boolean
  canEdit?: boolean
}

export interface ReportRunRequest {
  name?: string
  table: string
  query?: string
  chartType?: ChartType
  aggregate?: AggregateKind
  groupBy?: string
  bucket?: BucketKind
  metricField?: string
  targetQuery?: string
  sort?: SortKind
  limit?: number
}

export interface AggregateRow {
  key: string
  label: string
  count: number
  matched?: number
  value: number
  share: number
  drillQuery?: string
}

export interface AggregateResult {
  table: string
  tableLabel: string
  aggregate: AggregateKind
  groupBy?: string
  groupByLabel?: string
  bucket: BucketKind
  metricField?: string
  metricLabel?: string
  totalRecords: number
  totalMatched?: number
  summaryValue: number
  totalGroups: number
  truncated?: boolean
  baseQuery?: string
  rows: AggregateRow[]
  generatedAt: string
}

export interface DashboardWidget {
  id?: string
  reportId: string
  reportName?: string
  table?: string
  chartType?: ChartType
  title?: string
  width: 1 | 2
  position: number
}

export interface Dashboard {
  id?: string
  name: string
  description?: string
  isDefault: boolean
  shared: boolean
  canEdit?: boolean
  widgets: DashboardWidget[]
}

export interface WidgetResult {
  widget: DashboardWidget
  /** Missing if you can't read what it is about. */
  report?: Report
  result?: AggregateResult
  forbidden?: boolean
  error?: string
}

export interface DashboardRunResult {
  dashboard: Dashboard
  widgets: WidgetResult[]
  generatedAt: string
}

export const listReports = (table?: string) =>
  call<{ reports: Report[] }>('GET', `/reports${table ? `?table=${encodeURIComponent(table)}` : ''}`)

export const getReport = (id: string) =>
  call<Report>('GET', `/reports/${encodeURIComponent(id)}`)

export const createReport = (body: Report) =>
  call<Report>('POST', '/reports', body)

export const updateReport = (id: string, body: Report) =>
  call<Report>('PUT', `/reports/${encodeURIComponent(id)}`, body)

export const deleteReport = (id: string) =>
  call<undefined>('DELETE', `/reports/${encodeURIComponent(id)}`)

export const runAdHocReport = (body: ReportRunRequest) =>
  call<AggregateResult>('POST', '/reports/run', body)

export const runSavedReport = (id: string) =>
  call<{ report: Report; result: AggregateResult }>('GET', `/reports/${encodeURIComponent(id)}/run`)

export const savedReportCsvUrl = (id: string) =>
  `/api/servidora/1/reports/${encodeURIComponent(id)}/export`

export const listDashboards = () =>
  call<{ dashboards: Dashboard[] }>('GET', '/dashboards')

export const createDashboard = (body: Dashboard) =>
  call<Dashboard>('POST', '/dashboards', body)

export const updateDashboard = (id: string, body: Dashboard) =>
  call<Dashboard>('PUT', `/dashboards/${encodeURIComponent(id)}`, body)

export const deleteDashboard = (id: string) =>
  call<undefined>('DELETE', `/dashboards/${encodeURIComponent(id)}`)

export const runDashboard = (id: string) =>
  call<DashboardRunResult>('GET', `/dashboards/${encodeURIComponent(id)}/run`)
