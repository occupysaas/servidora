import { onScopeDispose, ref, watch, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Reply } from '../api/client'

/** A list that the server searches and sends one page at a time. */
export function usePaged<T extends { total: number }>(size: number, fetch: (search: string, offset: number, limit: number, signal: AbortSignal) => Promise<Reply<T>>) {
  const { t } = useI18n()
  const text = ref('')
  const page = ref(1)
  const found = ref() as Ref<T | undefined>
  const problem = ref('')
  const loading = ref(false)
  let running: AbortController | undefined
  async function load() {
    running?.abort()
    const { signal } = (running = new AbortController())
    problem.value = ''
    loading.value = true
    const { data, error } = await fetch(text.value.trim(), (page.value - 1) * size, size, signal)
    if (signal.aborted) return
    loading.value = false
    // The last entry of the last page can be gone.
    if (data && page.value > 1 && (page.value - 1) * size >= data.total) page.value = Math.max(1, Math.ceil(data.total / size))
    else if (data) found.value = data
    else problem.value = error?.message ?? t('error.text')
  }
  watch(page, load, { immediate: true })
  let timer: ReturnType<typeof setTimeout> | undefined
  watch(text, () => {
    clearTimeout(timer)
    timer = setTimeout(() => (page.value === 1 ? void load() : (page.value = 1)), 200)
  })
  onScopeDispose(() => {
    clearTimeout(timer)
    running?.abort()
  })
  return { size, text, page, found, problem, loading, load }
}
