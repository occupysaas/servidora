import type { AggregateKind, AggregateRow, BucketKind } from './api'

const ageKeyMap: Record<string, string> = {
  lt_24h: 'reports.age.lt_24h',
  '1_3d': 'reports.age.1_3d',
  '3_7d': 'reports.age.3_7d',
  '7_30d': 'reports.age.7_30d',
  gt_30d: 'reports.age.gt_30d',
  future: 'reports.age.future',
  empty: 'reports.age.empty',
}

/** Maps an age bucket key to its i18n message key when bucket === 'age'. */
export function ageBucketMessageKey(bucket: BucketKind, key: string): string | undefined {
  if (bucket !== 'age') return undefined
  return ageKeyMap[key]
}

/** Formats a numeric report value cleanly for the active locale. */
export function formatMetric(value: number, aggregate: AggregateKind, locale = 'en'): string {
  if (!Number.isFinite(value)) return '0'
  if (aggregate === 'percent') {
    const formatted = new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(value)
    return `${formatted}%`
  }
  const maxFrac = aggregate === 'count' ? 0 : 2
  return new Intl.NumberFormat(locale, { maximumFractionDigits: maxFrac }).format(value)
}

/** Formats a percentage share (0-100). */
export function formatShare(share: number, locale = 'en'): string {
  if (!Number.isFinite(share)) return '0%'
  return `${new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }).format(share)}%`
}

/** Builds a link to the Records list page with an optional encoded query. */
export function recordsLink(table: string, query?: string): string {
  const base = `/records/${encodeURIComponent(table)}`
  return query ? `${base}?query=${encodeURIComponent(query)}` : base
}

export interface LinePoint {
  x: number
  y: number
  label: string
  value: number
  count: number
  drillQuery?: string
}

export interface LineGeometry {
  width: number
  height: number
  padLeft: number
  padRight: number
  padTop: number
  padBottom: number
  minY: number
  maxY: number
  points: LinePoint[]
  polyline: string
  areaPath: string
  ticks: { y: number; value: number }[]
}

/** Computes responsive SVG coordinates for a line/volume chart. */
export function buildLineGeometry(rows: AggregateRow[], aggregate: AggregateKind): LineGeometry {
  const width = 560
  const height = 200
  const padLeft = 48
  const padRight = 18
  const padTop = 16
  const padBottom = 30
  const plotW = width - padLeft - padRight
  const plotH = height - padTop - padBottom

  const rawMax = rows.reduce((m, r) => Math.max(m, r.value), 0)
  const rawMin = rows.reduce((m, r) => Math.min(m, r.value), 0)
  // Zero is always in it, so that the area shows how much something is.
  const minY = rawMin < 0 ? -niceCeiling(-rawMin) : 0
  const maxY = aggregate === 'percent' ? 100 : rawMax <= 0 && rawMin < 0 ? 0 : niceCeiling(rawMax)
  const place = (value: number) => round1(padTop + plotH - ((value - minY) / (maxY - minY)) * plotH)

  const points: LinePoint[] = rows.map((row, idx) => {
    const ratioX = rows.length <= 1 ? 0.5 : idx / (rows.length - 1)
    return {
      x: round1(padLeft + ratioX * plotW),
      y: place(row.value),
      label: row.label,
      value: row.value,
      count: row.count,
      drillQuery: row.drillQuery,
    }
  })

  const baselineY = place(0)
  const polyline = points.map((p) => `${p.x},${p.y}`).join(' ')
  const areaPath = points.length > 0
    ? `M ${points[0]!.x} ${baselineY} ` + points.map((p) => `L ${p.x} ${p.y}`).join(' ') + ` L ${points.at(-1)!.x} ${baselineY} Z`
    : ''

  const tickCount = 4
  const ticks = Array.from({ length: tickCount + 1 }, (_, i) => {
    const frac = i / tickCount
    return {
      y: round1(padTop + plotH - frac * plotH),
      value: Math.round((minY + frac * (maxY - minY)) * 100) / 100,
    }
  })

  return { width, height, padLeft, padRight, padTop, padBottom, minY, maxY, points, polyline, areaPath, ticks }
}

export interface DonutSegment {
  key: string
  label: string
  count: number
  value: number
  share: number
  color: string
  dashArray: string
  dashOffset: number
  drillQuery?: string
}

/** Semantic CSS colors grounded in Servidora's light/dark token palette. */
export const chartColors = [
  'var(--accent)',
  'var(--selected-rule)',
  'var(--focus)',
  'var(--ink)',
  'var(--muted)',
  'var(--brand)',
] as const

/** Computes SVG circle stroke-dasharray segments for a donut chart (r=42).
 * There are none if the values aren't parts of a whole. */
export function buildDonutSegments(rows: AggregateRow[], radius = 42): DonutSegment[] {
  const circumference = 2 * Math.PI * radius
  const total = rows.reduce((sum, r) => sum + r.value, 0)
  if (total <= 0 || rows.some((r) => r.value < 0)) return []

  let offset = 0
  return rows.map((row, idx) => {
    const frac = row.value / total
    const len = frac * circumference
    const seg: DonutSegment = {
      key: row.key,
      label: row.label,
      count: row.count,
      value: row.value,
      share: frac * 100,
      color: chartColors[idx % chartColors.length]!,
      dashArray: `${round1(len)} ${round1(circumference)}`,
      dashOffset: offset === 0 ? 0 : round1(-offset),
      drillQuery: row.drillQuery,
    }
    offset += len
    return seg
  })
}

function niceCeiling(v: number): number {
  if (v <= 4) return Math.ceil(v) || 4
  const exp = Math.pow(10, Math.floor(Math.log10(v)))
  const norm = v / exp
  const step = norm <= 1 ? 1 : norm <= 2 ? 2 : norm <= 5 ? 5 : 10
  return step * exp
}

function round1(n: number): number {
  return Math.round(n * 10) / 10
}
