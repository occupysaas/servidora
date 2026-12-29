import { call } from '../api/client'

export interface ArticleLink {
  id: string
  pageId: string
  title: string
  url: string
  spaceId: string
  spaceName: string
  createdFromIncident: boolean
  linkedBy: string
  linkedAt: string
}

export interface IncidentArticlesResponse {
  configured: boolean
  baseUrl?: string
  defaultSpace?: string
  canWrite: boolean
  resolved: boolean
  articles: ArticleLink[]
}

export interface ArticleSuggestion {
  pageId: string
  title: string
  spaceId: string
  spaceName: string
  excerpt: string
  url: string
  modifiedAt?: string
}

export interface ArticleSuggestionsResponse {
  configured: boolean
  query: string
  suggestions: ArticleSuggestion[]
}

export interface SophidoraSpace {
  id: string
  key: string
  name: string
}

export interface SophidoraSpacesResponse {
  spaces: SophidoraSpace[]
  defaultSpaceId?: string
}

export interface ArticleDraft {
  number: string
  title: string
  summary: string
  resolution: string
  category: string
  storageHtml: string
  configured: boolean
}

export interface LinkArticleInput {
  pageId?: string
  title?: string
  url?: string
  spaceId?: string
  spaceName?: string
}

export interface CreateArticleInput {
  spaceId?: string
  title?: string
  summary?: string
  resolution?: string
}

export const getIncidentArticles = (id: string) =>
  call<IncidentArticlesResponse>('GET', `/incidents/${encodeURIComponent(id)}/articles`)

export const getIncidentSuggestions = (id: string, query = '', signal?: AbortSignal) => {
  const params = new URLSearchParams()
  if (query.trim()) params.set('q', query.trim())
  const suffix = params.toString() ? `?${params}` : ''
  return call<ArticleSuggestionsResponse>('GET', `/incidents/${encodeURIComponent(id)}/articles/suggestions${suffix}`, undefined, signal)
}

export const linkIncidentArticle = (id: string, input: LinkArticleInput) =>
  call<ArticleLink>('POST', `/incidents/${encodeURIComponent(id)}/articles`, input)

export const unlinkIncidentArticle = (id: string, linkId: string) =>
  call<void>('DELETE', `/incidents/${encodeURIComponent(id)}/articles/${encodeURIComponent(linkId)}`)

export const getArticleDraft = (id: string) =>
  call<ArticleDraft>('GET', `/incidents/${encodeURIComponent(id)}/articles/draft`)

export const createIncidentArticle = (id: string, input: CreateArticleInput) =>
  call<ArticleLink>('POST', `/incidents/${encodeURIComponent(id)}/articles/create`, input)

export const listSophidoraSpaces = () =>
  call<SophidoraSpacesResponse>('GET', '/sophidora/spaces')

/** Allows only http:// and https:// URLs with a host for external links. */
export function isSafeArticleUrl(raw: string): boolean {
  const trimmed = raw.trim()
  if (!trimmed) return false
  try {
    const parsed = new URL(trimmed)
    return (parsed.protocol === 'http:' || parsed.protocol === 'https:') && Boolean(parsed.hostname) && !parsed.username && !parsed.password
  } catch {
    return false
  }
}

/** Filters out suggestions whose pageId is already linked to the incident. */
export function filterUnlinkedSuggestions(suggestions: readonly ArticleSuggestion[], linked: readonly ArticleLink[]): ArticleSuggestion[] {
  const linkedIds = new Set(linked.map((a) => a.pageId).filter(Boolean))
  return suggestions.filter((s) => !linkedIds.has(s.pageId))
}

/** Renders an article outline as Markdown, with headings in the language of the page. */
export function formatArticleDraftText(draft: ArticleDraft, t: (key: string) => string): string {
  const lines = [`# ${draft.title}`, '']
  if (draft.summary.trim()) {
    lines.push(`## ${t('articles.summary')}`, '', draft.summary.trim(), '')
  }
  if (draft.resolution.trim()) {
    lines.push(`## ${t('articles.resolution')}`, '', draft.resolution.trim(), '')
  }
  const meta: string[] = []
  if (draft.category.trim()) meta.push(`- ${t('articles.category')}: ${draft.category.trim()}`)
  if (draft.number.trim()) meta.push(`- ${t('articles.source')}: ${draft.number.trim()}`)
  if (meta.length) {
    lines.push(`## ${t('record.details')}`, '', ...meta)
  }
  return lines.join('\n').trim()
}
