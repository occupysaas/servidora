<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { catchFocus, pageHeading } from '../app/focus'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import TabList from '../ui/TabList.vue'
import TabPanel from '../ui/TabPanel.vue'
import { useTabs } from '../ui/tabs'
import { getApprovals, stateNames, type Line } from './api'
import ApprovalDialog from './ApprovalDialog.vue'

// What someone is asked to approve, and what they were asked before. The address
// has the tab, the page and the open approval.
const size = 60
const { t } = useI18n()
const { moment } = useFields()
const route = useRoute()
const router = useRouter()
const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : '')
const change = (query: LocationQueryRaw) => router.push({ query: { ...route.query, ...query } })
const page = computed({ get: () => Math.max(1, Math.trunc(Number(one('page'))) || 1), set: (n) => void change({ page: n > 1 ? n : undefined }) })
const tab = computed({ get: () => one('tab'), set: (key) => void change({ tab: key === 'waiting' ? undefined : key, page: undefined }) })
const { active } = useTabs(() => [{ key: 'waiting', label: t('approval.waiting') }, { key: 'answered', label: t('approval.answered') }], tab)
const found = ref<{ approvals: Line[]; total: number }>()
const problem = ref('')
let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  problem.value = ''
  const { data, error } = await getApprovals(active.value === 'answered', (page.value - 1) * size, signal)
  if (signal.aborted) return
  // The last approval of a later page was answered.
  if (data && !data.approvals.length && page.value > 1) return void change({ page: undefined })
  if (data) found.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch(active, () => (found.value = undefined))
watch([active, page], load, { immediate: true })
onBeforeUnmount(() => running?.abort())
async function answered() {
  await change({ open: undefined })
  await load()
  void catchFocus(pageHeading)
}
</script>

<template>
  <PageHeader :title="t('approval.title')" />
  <TabList class="mb-6" :label="t('approval.title')" />
  <TabPanel v-for="key in ['waiting', 'answered']" :key="key" :tab="key">
    <template v-if="active === key">
      <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
      <LoadingSpinner v-else-if="!found" />
      <EmptyState v-else-if="!found.total" :title="t('approval.none')" :text="t('approval.noneText')" />
      <template v-else>
        <ul class="grid gap-2">
          <li v-for="line in found.approvals" :key="line.id">
            <button type="button" class="grid w-full cursor-pointer gap-x-4 gap-y-1 rounded border border-hair px-4 py-3 text-start wrap-anywhere hover:border-rule hover:bg-tag sm:grid-cols-[8rem_1fr_12rem_12rem]" @click="change({ open: line.id })">
              <span class="text-muted"><bdi>{{ line.number }}</bdi></span>
              <span class="font-bold"><bdi>{{ line.name }}</bdi></span>
              <span v-if="key === 'waiting'"><bdi>{{ line.openedBy }}</bdi></span>
              <span v-else>{{ t(stateNames[line.state]) }}</span>
              <span class="text-muted">{{ moment(line.askedAt) }}</span>
            </button>
          </li>
        </ul>
        <PageControl v-model="page" :size="size" :total="found.total" />
      </template>
    </template>
  </TabPanel>
  <ApprovalDialog :id="one('open')" @close="change({ open: undefined })" @answered="answered" />
</template>
