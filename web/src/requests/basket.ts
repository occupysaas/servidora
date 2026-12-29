import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import { useSessionStore } from '../stores/session'
import type { Wanted } from './api'

export interface Entry extends Wanted { key: number; name: string; /** The labels of its questions, to name what is wrong. */ labels: Record<string, string> }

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
  const add = (entry: Omit<Entry, 'key'>) => keep([...entries.value, { ...entry, key: Math.max(0, ...entries.value.map((e) => e.key)) + 1 }])
  const remove = (key: number) => keep(entries.value.filter((e) => e.key !== key))
  return { entries, add, remove, empty: () => keep([]) }
})
