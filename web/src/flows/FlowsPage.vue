<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'
import { listFlows, type FlowSummary } from './api'
import FlowDialog from './FlowDialog.vue'
import FlowMetaDialog from './FlowMetaDialog.vue'

// All declarative flows, for administrators.
const size = 50
const { t, n } = useI18n()
const route = useRoute()
const router = useRouter()
const text = ref('')
const page = ref(1)
const found = ref<{ flows: FlowSummary[]; total: number }>()
const problem = ref('')
const loading = ref(false)
const creating = ref(false)

const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : undefined)
const change = (query: LocationQueryRaw) => ({ query: { ...route.query, ...query } })
const show = (id?: string) => void router.push(change({ open: id, tab: undefined }))
const tab = computed({
  get: () => one('tab') ?? '',
  set: (key) => { if (key && one('open')) void router.replace(change({ tab: key === 'steps' ? undefined : key })) },
})

let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  problem.value = ''
  loading.value = true
  const { data, error } = await listFlows(text.value.trim(), (page.value - 1) * size, size, signal)
  if (signal.aborted) return
  loading.value = false
  if (data) found.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch(page, load, { immediate: true })
let timer: ReturnType<typeof setTimeout> | undefined
watch(text, () => {
  clearTimeout(timer)
  timer = setTimeout(() => (page.value === 1 ? void load() : (page.value = 1)), 200)
})
onBeforeUnmount(() => {
  clearTimeout(timer)
  running?.abort()
})
</script>

<template>
  <PageHeader :title="t('flows.title')">
    <AppButton variant="primary" @click="creating = true">{{ t('action.create') }}</AppButton>
  </PageHeader>
  <FormField class="max-w-sm" :label="t('flow.find')">
    <TextInput v-model="text" type="search" autocomplete="off" />
  </FormField>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
    <AppButton @click="load">{{ t('error.retry') }}</AppButton>
  </EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <EmptyState v-else-if="!found.flows.length" :title="t('flow.none')" :text="t('flow.noneText')" quiet />
  <div v-else :aria-busy="loading">
    <div role="region" :aria-label="t('flows.title')" tabindex="0" class="overflow-x-auto rounded border border-hair">
      <table class="w-full border-collapse text-start">
        <thead>
          <tr class="border-b border-rule bg-tag">
            <th v-for="col in ['flow.name', 'flow.table', 'flow.triggerLabel', 'flow.stepsCount', 'flow.status']" :key="col" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(col) }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in found.flows" :key="item.id" class="border-b border-hair last:border-0 hover:bg-tag">
            <td class="min-w-32 px-3 py-1">
              <button type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline wrap-break-word hover:text-accent-hover" @click="show(item.id)">
                <bdi>{{ item.name }}</bdi>
              </button>
            </td>
            <td class="px-3 py-1"><bdi>{{ item.tableLabel }} ({{ item.table }})</bdi></td>
            <td class="px-3 py-1 whitespace-nowrap">{{ t(`flow.trigger.${item.triggerEvent}`) }}</td>
            <td class="px-3 py-1">{{ n(item.stepCount) }}</td>
            <td class="px-3 py-1 whitespace-nowrap">{{ t(item.active ? 'flow.statusActive' : 'flow.statusInactive') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <PageControl v-model="page" :size="size" :total="found.total" />
  </div>
  <FlowMetaDialog v-model:open="creating" @saved="(created) => { void load(); show(created.id) }" />
  <FlowDialog v-model:tab="tab" :flow-id="one('open')" @close="show()" @changed="load" />
</template>
