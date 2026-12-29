import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Reply } from '../api/client'
import { focusError } from '../app/focus'

/** What a small form needs to save: whether it is busy and what is wrong.
 * `shown` are the fields with a place for their own message. */
export function useSave(id: string, shown: readonly string[]) {
  const { t } = useI18n()
  const busy = ref(false)
  const problems = ref<Record<string, string>>({})
  const failure = ref('')
  function reset() {
    problems.value = {}
    failure.value = ''
  }
  /** Checks, sends and answers what came back, or nothing if it didn't work. */
  async function save<T>(wrong: Record<string, string>, send: () => Promise<Reply<T>>): Promise<T | undefined> {
    if (busy.value) return
    reset()
    problems.value = Object.fromEntries(Object.entries(wrong).filter(([, text]) => text))
    if (Object.keys(problems.value).length) return void focusError(`#${id}`)
    busy.value = true
    const { data, error } = await send()
    busy.value = false
    if (data) return data
    problems.value = error?.fields ?? {}
    const others = Object.entries(problems.value).filter(([name]) => !shown.includes(name)).map(([, text]) => text)
    if (others.length || !Object.keys(problems.value).length) failure.value = [error?.message ?? t('error.connection'), ...others].join(' ')
    void focusError(`#${id}`)
  }
  return { busy, problems, failure, reset, save }
}
