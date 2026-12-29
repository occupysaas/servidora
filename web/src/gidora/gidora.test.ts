import { describe, expect, it } from 'vitest'
import { safeLink, statusTone } from './api'

describe('gidora helpers', () => {
  it('accepts only http and https issue links', () => {
    expect(safeLink('https://gidora.example.com/browse/OPS-1')).toBe('https://gidora.example.com/browse/OPS-1')
    expect(safeLink('http://gidora.internal:8080/browse/OPS-2')).toBe('http://gidora.internal:8080/browse/OPS-2')
    expect(safeLink('javascript:alert(1)')).toBeUndefined()
    expect(safeLink('data:text/html,<h1>x</h1>')).toBeUndefined()
    expect(safeLink('')).toBeUndefined()
  })

  it('maps Gidora status categories to theme tokens', () => {
    expect(statusTone('done', false)).toContain('selected')
    expect(statusTone('indeterminate', false)).toContain('border-rule')
    expect(statusTone('new', false)).toContain('bg-tag')
    expect(statusTone('done', true)).toContain('accent')
    expect(statusTone('deleted', false)).toContain('accent')
  })
})
