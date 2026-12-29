/** Servidora's own API. The contract is api/openapi.json. */
const base = '/api/servidora/1'

export interface User {
  id: string
  email: string
  name: string
  administrator: boolean
  staff: boolean
}

export interface Problem {
  message: string
  /** What is wrong with each field, by name. */
  fields?: Record<string, string>
}

export interface Reply<T> {
  /** 0 if the server couldn't be reached. */
  status: number
  ok: boolean
  data?: T
  /** How many there are in all, for a page of records. */
  total?: number
  error?: Problem
}

let refused: () => void = () => {}
/** Calls back when the server refuses a request because nobody is signed in. */
export const onRefused = (then: () => void) => (refused = then)

/** `path` is one of our own API, or a whole path that starts with /api/. */
export async function call<T>(method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, body?: unknown, signal?: AbortSignal): Promise<Reply<T>> {
  try {
    const response = await fetch(path.startsWith('/api/') ? path : base + path, {
      method,
      signal,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    return await readReply<T>(response, path)
  } catch {
    return { status: 0, ok: false }
  }
}

/** Sends a multipart/form-data request to `path`. */
export async function upload<T>(path: string, body: FormData, signal?: AbortSignal): Promise<Reply<T>> {
  try {
    const response = await fetch(path.startsWith('/api/') ? path : base + path, {
      method: 'POST',
      signal,
      body,
    })
    return await readReply<T>(response, path)
  } catch {
    return { status: 0, ok: false }
  }
}

async function readReply<T>(response: Response, path: string): Promise<Reply<T>> {
  const { status, ok } = response
  if (status === 401 && path !== '/session') refused()
  if (!ok) {
    const answer = (await response.json().catch(() => undefined)) as { error?: Problem } | undefined
    return { status, ok, error: answer?.error }
  }
  const count = response.headers.get('X-Total-Count')
  return { status, ok, data: status === 204 ? undefined : ((await response.json()) as T), total: count === null ? undefined : Number(count) }
}
