<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import { getRequests, type Line, type Request } from './api'
import RequestDetails from './RequestDetails.vue'

// What someone asked for, or others for them. The address has the page and the
// open request.
const size = 60
const { t } = useI18n()
const { moment } = useFields()
const route = useRoute()
const router = useRouter()
const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : '')
const change = (query: LocationQueryRaw) => void router.push({ query: { ...route.query, ...query } })
const page = computed({ get: () => Math.max(1, Math.trunc(Number(one('page'))) || 1), set: (n) => change({ page: n > 1 ? n : undefined }) })
const found = ref<{ requests: Line[]; total: number }>()
const problem = ref('')
let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  problem.value = ''
  const { data, error } = await getRequests((page.value - 1) * size, signal)
  if (signal.aborted) return
  if (data) found.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch(page, load, { immediate: true })
onBeforeUnmount(() => running?.abort())
const open = computed({ get: () => !!one('open'), set: (is) => { if (!is) change({ open: undefined }) } })
const shown = ref<Request>()
const drafts = ref<Record<string, string>>({})
const unsent = computed(() => Object.values(drafts.value).some((text) => text.trim()))
watch(() => one('open'), () => {
  shown.value = undefined
  drafts.value = {}
})
const title = computed(() => (shown.value ? `${shown.value.number}: ${shown.value.shortDescription}` : t('request.title')))
</script>

<template>
  <PageHeader :title="t('request.mine')"><AppButton to="/catalog">{{ t('request.new') }}</AppButton></PageHeader>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <EmptyState v-else-if="!found.total" :title="t('request.none')" :text="t('request.noneText')" />
  <template v-else>
    <ul class="grid gap-2">
      <li v-for="request in found.requests" :key="request.id">
        <button type="button" class="grid w-full cursor-pointer gap-x-4 gap-y-1 rounded border border-hair px-4 py-3 text-start wrap-anywhere hover:border-rule hover:bg-tag sm:grid-cols-[8rem_1fr_10rem_12rem]" @click="change({ open: request.id })">
          <span class="text-muted"><bdi>{{ request.number }}</bdi></span>
          <span class="font-bold"><bdi>{{ request.shortDescription || '–' }}</bdi></span>
          <span :class="{ 'text-muted': !request.active }"><bdi>{{ request.state }}</bdi></span>
          <span class="text-muted">{{ moment(request.openedAt) }}</span>
        </button>
      </li>
    </ul>
    <PageControl v-model="page" :size="size" :total="found.total" />
  </template>
  <AppDialog v-model:open="open" :dirty="unsent" large :title="title">
    <template #title><bdi class="tracking-normal normal-case">{{ title }}</bdi></template>
    <RequestDetails v-if="open" v-model:drafts="drafts" :id="one('open')" @loaded="shown = $event" @open="(table, id) => router.push(`/records/${table}?open=${table}/${id}`)" />
  </AppDialog>
</template>
