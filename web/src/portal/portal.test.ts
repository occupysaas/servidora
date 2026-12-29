import { describe, expect, it } from 'vitest'
import { formatTicketKey, parseTicketKey, safeBrandColor, validateIncidentDraft } from './api'

describe('portal helpers', () => {
  it('parses and formats valid ticket keys and rejects malformed ones', () => {
    const id = '019501234567789abcdef0123456789a'
    expect(formatTicketKey('incident', id)).toBe(`incident/${id}`)
    expect(parseTicketKey(`incident/${id}`)).toEqual({ kind: 'incident', id })
    expect(parseTicketKey(`request/${id}`)).toEqual({ kind: 'request', id })
    expect(parseTicketKey('')).toBeUndefined()
    expect(parseTicketKey(`task/${id}`)).toBeUndefined()
    expect(parseTicketKey('incident/not-hex')).toBeUndefined()
    expect(parseTicketKey('incident/019501234567789abcdef0123456789a/extra')).toBeUndefined()
  })

  it('validates incident report drafts', () => {
    expect(validateIncidentDraft({ shortDescription: '   ', description: '' })).toEqual({ shortDescription: 'missing' })
    expect(validateIncidentDraft({ shortDescription: 'a'.repeat(256), description: '' })).toEqual({ shortDescription: 'long' })
    expect(validateIncidentDraft({ shortDescription: 'VPN down', description: 'b'.repeat(32001) })).toEqual({ description: 'long' })
    expect(validateIncidentDraft({ shortDescription: 'VPN down', description: 'Drops every 10 minutes' })).toEqual({})
  })

  it('accepts only 6-digit hex brand colours', () => {
    expect(safeBrandColor('#1f9d57')).toBe('#1f9d57')
    expect(safeBrandColor('  #AABBCC  ')).toBe('#AABBCC')
    expect(safeBrandColor('#fff')).toBe('')
    expect(safeBrandColor('red')).toBe('')
    expect(safeBrandColor('#111111;color:red')).toBe('')
    expect(safeBrandColor(undefined)).toBe('')
  })
})
