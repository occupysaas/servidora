import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import { useSessionStore } from '../stores/session'
import type { Answers } from '../catalog/answers'
import type { Question } from '../catalog/api'

/** An item with its questions as they were, and the answers as someone typed them. */
export interface Entry { key: number; item: string; name: string; questions: Question[]; answers: Answers }

/** What someone collected before they send it. It stays in this tab when the
 * page loads again, and goes away when they sign out. */
export const useBasketStore = defineStore('basket', () => {
  const session = useSessionStore()
  const entries = ref<Entry[]>([])
  const place = () => `basket:${session.user?.id}`
  watch(() => session.user?.id, (id) => {
    entries.value = []
    if (!id) return
    try {
      const kept: unknown = JSON.parse(sessionStorage.getItem(place()) ?? '[]')
      if (Array.isArray(kept)) entries.value = kept as Entry[]
    } catch { /* The browser keeps nothing. Then the basket only lasts until the page loads again. */ }
  }, { immediate: true })
  function keep(now: Entry[]) {
    entries.value = now
    try { sessionStorage.setItem(place(), JSON.stringify(now)) } catch { /* as above */ }
  }
  /** Adds an entry, or puts it in the place of the one with `key`. */
  function put(entry: Omit<Entry, 'key'>, key?: number) {
    if (entries.value.some((e) => e.key === key)) keep(entries.value.map((e) => (e.key === key ? { ...entry, key } : e)))
    else keep([...entries.value, { ...entry, key: Math.max(0, ...entries.value.map((e) => e.key)) + 1 }])
  }
  const remove = (key: number) => keep(entries.value.filter((e) => e.key !== key))
  return { entries, put, remove, empty: () => keep([]) }
})
