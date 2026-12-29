<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { stateNames } from '../approvals/api'
import FilesSection from '../records/FilesSection.vue'
import JournalSection from '../records/JournalSection.vue'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { getRequest, type Answer, type Request } from './api'

// A request with its items, answers and tasks. `inside` is for the page of a
// record that belongs to it, which shows the rest itself.
const props = defineProps<{ id: string; inside?: boolean; portal?: boolean }>()
const emit = defineEmits<{ open: [table: string, id: string]; loaded: [request: Request] }>()
/** What isn't posted yet, for whoever closes the dialog around it. */
const drafts = defineModel<Record<string, string>>('drafts', { default: () => ({}) })
const { t } = useI18n()
const { show, moment } = useFields()
const request = ref<Request>()
const missing = ref(false)
const shown = ref(new Set<string>())
function toggle(id: string) {
  if (!shown.value.delete(id)) shown.value.add(id)
}
const problem = ref('')
async function load() {
  const { id } = props
  request.value = undefined
  missing.value = false
  problem.value = ''
  const { data, error, status } = await getRequest(id)
  if (props.id !== id) return
  request.value = data
  // Many at once would be long to scroll through and slow to draw.
  shown.value = new Set(data && data.items.length <= 5 ? data.items.map((i) => i.id) : data?.items.filter((i) => i.id === id || i.tasks.some((x) => x.id === id)).map((i) => i.id))
  if (data) emit('loaded', data)
  missing.value = status === 404
  problem.value = data ? '' : error?.message ?? t('error.text')
}
watch(() => props.id, load, { immediate: true })
const said = (a: Answer) => show({ name: a.name, label: a.label, type: a.type, decimals: /\.(\d+)$/.exec(a.value)?.[1]?.length }, { value: a.value, display_value: a.shown ?? a.value }) || '–'
</script>

<template>
  <template v-if="missing && inside" />
  <EmptyState v-else-if="problem" :title="t('error.title')" :text="problem"><AppButton v-if="!missing" @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!request" />
  <template v-else>
    <h3 v-if="inside" class="mb-3 border-b border-hair pb-1 text-lg font-bold">{{ t('request.title') }}: <button type="button" class="min-h-6 cursor-pointer text-accent underline hover:text-accent-hover" @click="emit('open', 'sc_request', request.id)">{{ request.number }}</button></h3>
    <dl class="mb-6 grid gap-x-6 gap-y-4 sm:grid-cols-2 lg:grid-cols-4">
      <div><dt class="text-muted">{{ t('request.state') }}</dt><dd><bdi>{{ request.state }}</bdi></dd></div>
      <div><dt class="text-muted">{{ t('request.for') }}</dt><dd class="wrap-anywhere"><bdi>{{ request.requestedFor || '–' }}</bdi></dd></div>
      <div><dt class="text-muted">{{ t('request.by') }}</dt><dd class="wrap-anywhere"><bdi>{{ request.openedBy || '–' }}</bdi></dd></div>
      <div><dt class="text-muted">{{ t('request.at') }}</dt><dd>{{ moment(request.openedAt) }}</dd></div>
    </dl>
    <section v-for="item in request.items" :key="item.id" class="mb-6 rounded border border-hair p-4">
      <h3 class="mb-3 flex flex-wrap items-baseline justify-between gap-2 text-lg font-bold wrap-anywhere"><button v-if="request.items.length > 5" type="button" class="min-h-6 cursor-pointer text-start underline hover:text-accent" :aria-expanded="shown.has(item.id)" @click="toggle(item.id)"><bdi>{{ item.name || '–' }}</bdi></button><bdi v-else>{{ item.name || '–' }}</bdi><span class="text-base font-normal text-muted"><bdi>{{ item.number }}</bdi>, <bdi>{{ item.state }}</bdi></span></h3>
      <template v-if="shown.has(item.id)">
      <dl v-if="item.answers.length" class="mb-4 grid gap-x-6 gap-y-3 sm:grid-cols-2">
        <div v-for="a in item.answers" :key="a.name" class="min-w-0"><dt class="text-muted"><bdi>{{ a.label }}</bdi></dt><dd class="wrap-anywhere whitespace-pre-wrap" dir="auto">{{ said(a) }}</dd></div>
      </dl>
      <ul v-if="item.approvals.length" class="mb-4" :aria-label="t('approval.title')">
        <li v-for="(a, i) in item.approvals" :key="i" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-t border-hair py-1 wrap-anywhere">
          <span><bdi>{{ a.name || '–' }}</bdi><span v-if="a.reason" class="block text-sm text-muted" dir="auto">{{ a.reason }}</span></span>
          <span :class="a.state === 'cancelled' ? 'text-muted' : 'font-bold'">{{ a.state ? t(stateNames[a.state]) : '' }}</span>
        </li>
      </ul>
      <ol v-if="item.tasks.length || item.upcoming.length" :aria-label="t('step.title')">
        <li v-for="task in item.tasks" :key="task.id" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-t border-hair py-1 wrap-anywhere">
          <button v-if="request.agent && !portal" type="button" class="min-h-6 cursor-pointer text-start text-accent underline hover:text-accent-hover" @click="emit('open', 'sc_task', task.id)"><bdi>{{ task.shortDescription || '–' }}</bdi></button>
          <bdi v-else>{{ task.shortDescription || '–' }}</bdi>
          <span :class="task.active ? 'font-bold' : 'text-muted'"><bdi>{{ task.state }}</bdi></span>
        </li>
        <li v-for="(text, i) in item.upcoming" :key="i" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-t border-hair py-1 text-muted wrap-anywhere"><bdi>{{ text }}</bdi><span>{{ t('request.later') }}</span></li>
      </ol>
      </template>
    </section>
    <template v-if="!inside">
      <JournalSection v-model:drafts="drafts" table="sc_request" :id="request.id" :public-only="portal" />
      <FilesSection table="sc_request" :id="request.id" :public-only="portal" />
    </template>
  </template>
</template>
