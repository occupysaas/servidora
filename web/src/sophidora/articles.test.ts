import { describe, expect, it } from 'vitest'
import { filterUnlinkedSuggestions, formatArticleDraftText, isSafeArticleUrl, type ArticleDraft, type ArticleLink, type ArticleSuggestion } from './api'

describe('isSafeArticleUrl', () => {
  it('accepts http and https URLs with a host', () => {
    expect(isSafeArticleUrl('https://wiki.example.com/pages/42')).toBe(true)
    expect(isSafeArticleUrl('http://127.0.0.1:8081/pages/1')).toBe(true)
  })

  it('rejects unsafe schemes, credentials, and malformed URLs', () => {
    expect(isSafeArticleUrl('')).toBe(false)
    expect(isSafeArticleUrl('javascript:alert(1)')).toBe(false)
    expect(isSafeArticleUrl('data:text/html,hi')).toBe(false)
    expect(isSafeArticleUrl('ftp://wiki.example.com/file')).toBe(false)
    expect(isSafeArticleUrl('https://user:pass@wiki.example.com/pages/1')).toBe(false)
    expect(isSafeArticleUrl('not a url')).toBe(false)
  })
})

describe('filterUnlinkedSuggestions', () => {
  it('removes pages already linked to the incident', () => {
    const suggestions: ArticleSuggestion[] = [
      { pageId: '10', title: 'VPN guide', spaceId: '1', spaceName: 'IT', excerpt: 'Restart VPN', url: 'https://wiki.example.com/pages/10' },
      { pageId: '11', title: 'DNS guide', spaceId: '1', spaceName: 'IT', excerpt: 'Flush DNS', url: 'https://wiki.example.com/pages/11' },
    ]
    const linked: ArticleLink[] = [
      { id: 'a1', pageId: '10', title: 'VPN guide', url: 'https://wiki.example.com/pages/10', spaceId: '1', spaceName: 'IT', createdFromIncident: false, linkedBy: 'Ada', linkedAt: '2026-12-29T00:00:00Z' },
    ]
    expect(filterUnlinkedSuggestions(suggestions, linked).map((s) => s.pageId)).toEqual(['11'])
  })
})

describe('formatArticleDraftText', () => {
  it('renders structured markdown outline with issue, resolution, and details', () => {
    const draft: ArticleDraft = {
      number: 'INC0000042',
      title: 'VPN drops on macOS',
      summary: 'VPN disconnects every 15 minutes.',
      resolution: 'Solved (permanently)\n\nDisabled IPv6 fallback.',
      category: 'Network / VPN',
      storageHtml: '<h2>Issue</h2><p>VPN disconnects every 15 minutes.</p>',
      configured: false,
    }
    const text = formatArticleDraftText(draft, (key) => `<${key}>`)
    expect(text).toContain('# VPN drops on macOS')
    expect(text).toContain('## <articles.summary>')
    expect(text).toContain('VPN disconnects every 15 minutes.')
    expect(text).toContain('## <articles.resolution>')
    expect(text).toContain('Disabled IPv6 fallback.')
    expect(text).toContain('- <articles.category>: Network / VPN')
    expect(text).toContain('- <articles.source>: INC0000042')
  })
})
