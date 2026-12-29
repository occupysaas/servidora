import { describe, expect, it } from 'vitest'
import { formatDomains, isValidDomain, parseDomains } from './api'

describe('email domain helpers', () => {
  it('parses, lowercases, and deduplicates comma- and newline-separated domains', () => {
    expect(parseDomains('Example.COM, partner.org\nEXAMPLE.com  sub.domain.co.uk ')).toEqual([
      'example.com',
      'partner.org',
      'sub.domain.co.uk',
    ])
  })

  it('formats domains one per line', () => {
    expect(formatDomains(['a.example', 'b.example'])).toBe('a.example\nb.example')
  })

  it('validates DNS domain names strictly', () => {
    expect(isValidDomain('example.com')).toBe(true)
    expect(isValidDomain('sub.mail-1.example.co.uk')).toBe(true)
    expect(isValidDomain('http://example.com')).toBe(false)
    expect(isValidDomain('localhost')).toBe(false)
    expect(isValidDomain('*.example.com')).toBe(false)
    expect(isValidDomain('bad domain.com')).toBe(false)
  })
})
