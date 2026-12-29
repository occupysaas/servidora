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
})
