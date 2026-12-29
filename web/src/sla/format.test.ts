import { describe, expect, it } from 'vitest'
import { clampPercent, formatDuration, formatMinute, parseMinute } from './format'

describe('SLA formatting helpers', () => {
  it('formats durations cleanly', () => {
    expect(formatDuration(0)).toBe('0m')
    expect(formatDuration(-5)).toBe('0m')
    expect(formatDuration(45)).toBe('45s')
    expect(formatDuration(900)).toBe('15m')
    expect(formatDuration(3600)).toBe('1h')
    expect(formatDuration(5400)).toBe('1h 30m')
    expect(formatDuration(90000)).toBe('1d 1h')
  })

  it('formats and parses minute-of-day values', () => {
    expect(formatMinute(0)).toBe('00:00')
    expect(formatMinute(540)).toBe('09:00')
    expect(formatMinute(1020)).toBe('17:00')
    expect(formatMinute(1440)).toBe('24:00')

    expect(parseMinute('09:00')).toBe(540)
    expect(parseMinute('24:00')).toBe(1440)
    expect(parseMinute('24:01')).toBeUndefined()
    expect(parseMinute('12:60')).toBeUndefined()
    expect(parseMinute('bad')).toBeUndefined()
  })

  it('clamps percentages into [0, 100]', () => {
    expect(clampPercent(-10)).toBe(0)
    expect(clampPercent(42.6)).toBe(43)
    expect(clampPercent(135)).toBe(100)
    expect(clampPercent(Number.NaN)).toBe(0)
  })
})
