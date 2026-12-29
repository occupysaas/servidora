import { describe, expect, it } from 'vitest'
import { ageBucketMessageKey, buildDonutSegments, buildLineGeometry, formatMetric, recordsLink } from './format'

describe('report format and chart geometry', () => {
  it('formats counts, decimals, and percentages', () => {
    expect(formatMetric(42, 'count', 'en')).toBe('42')
    expect(formatMetric(94.5, 'percent', 'en')).toBe('94.5%')
    expect(formatMetric(123.456, 'avg', 'en')).toBe('123.46')
  })

  it('maps age bucket keys safely', () => {
    expect(ageBucketMessageKey('age', 'lt_24h')).toBe('reports.age.lt_24h')
    expect(ageBucketMessageKey('age', 'gt_30d')).toBe('reports.age.gt_30d')
    expect(ageBucketMessageKey('value', 'lt_24h')).toBeUndefined()
    expect(ageBucketMessageKey('age', 'other')).toBeUndefined()
  })

  it('builds drill-down record links', () => {
    expect(recordsLink('incident')).toBe('/records/incident')
    expect(recordsLink('task', 'active=true^priority=1')).toBe('/records/task?query=active%3Dtrue%5Epriority%3D1')
  })

  it('computes line chart coordinates and ceiling', () => {
    const geom = buildLineGeometry([
      { key: '2026-05-01', label: '2026-05-01', count: 2, value: 2, share: 40 },
      { key: '2026-05-02', label: '2026-05-02', count: 3, value: 3, share: 60 },
    ], 'count')
    expect(geom.points).toHaveLength(2)
    expect(geom.maxY).toBe(3)
    expect(geom.points[0]!.y).toBeGreaterThan(geom.points[1]!.y)
    expect(geom.areaPath.startsWith('M ')).toBe(true)
  })

  it('computes donut segments covering the full circle', () => {
    const segs = buildDonutSegments([
      { key: 'achieved', label: 'Achieved', count: 3, value: 3, share: 75 },
      { key: 'breached', label: 'Breached', count: 1, value: 1, share: 25 },
    ])
    expect(segs).toHaveLength(2)
    expect(segs[0]!.dashOffset).toBe(0)
    expect(segs[1]!.dashOffset).toBeLessThan(0)
  })

  const row = (key: string, value: number) => ({ key, label: key, count: 1, value, share: 50 })

  it('draws no parts of a whole for negative values, and keeps zeros', () => {
    expect(buildDonutSegments([row('a', 5), row('b', -2)])).toEqual([])
    expect(buildDonutSegments([row('a', 0), row('b', 0)])).toEqual([])
    const segs = buildDonutSegments([row('a', 3), row('b', 1), row('c', 0)])
    expect(segs.map((s) => s.share)).toEqual([75, 25, 0])
  })

  it('draws lines below zero', () => {
    const geom = buildLineGeometry([row('a', 8), row('b', -4), row('c', 0)], 'sum')
    const [a, b, zero] = geom.points.map((p) => p.y)
    expect(geom.minY).toBe(-4)
    expect(a!).toBeLessThan(zero!)
    expect(b!).toBeGreaterThan(zero!)
    expect(geom.areaPath).toContain(` ${zero} Z`)
    const below = buildLineGeometry([row('a', -1), row('b', -3)], 'sum')
    expect([below.minY, below.maxY]).toEqual([-3, 0])
  })
})
