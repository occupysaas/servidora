<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { call } from '../api/client'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import StepControl from '../ui/StepControl.vue'

interface Entry {
  id: number
  at: string
  by: string
  action: 'table_created' | 'table_changed' | 'field_added' | 'field_changed' | 'rules_changed' | 'record_created' | 'record_changed' | 'record_deleted'
  table: string
  record?: string
  detail: Record<string, unknown>
}

const { t } = useI18n()
const { moment } = useFields()
const before = ref<number>()
const found = ref<{ entries: Entry[]; more: boolean }>()
const problem = ref('')
const loading = ref(false)
async function load() {
  const from = before.value
  problem.value = ''
  loading.value = true
  const { data, error } = await call<{ entries: Entry[]; more: boolean }>('GET', `/log${from === undefined ? '' : `?before=${from}`}`)
  if (before.value !== from) return
  loading.value = false
  if (data) found.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch(before, load, { immediate: true })

const names = {
  table_created: 'log.tableCreated', table_changed: 'log.tableChanged', field_added: 'log.fieldAdded', field_changed: 'log.fieldChanged',
  rules_changed: 'log.rulesChanged', record_created: 'log.recordCreated', record_changed: 'log.recordChanged', record_deleted: 'log.recordDeleted',
}
const linked = (e: Entry) => (e.detail.names as Record<string, string> | undefined) ?? {}
/** What it is about. A record that only joins others has no name of its own. */
const about = (e: Entry) => (e.detail.name && e.detail.name === e.record ? Object.values(linked(e)) : [String(e.detail.name ?? e.detail.field ?? e.detail.label ?? '')].filter(Boolean))
const chosen = ref<Entry>()
const open = computed({ get: () => !!chosen.value, set: (is) => { if (!is) chosen.value = undefined } })
const text = (value: unknown) => JSON.stringify(value, null, 2)
</script>

<template>
  <PageHeader :title="t('log.title')" />
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <EmptyState v-else-if="!found.entries.length" :title="t('log.none')" quiet />
  <div v-else :aria-busy="loading">
    <LoadingSpinner v-if="loading" />
    <div role="region" :aria-label="t('log.title')" tabindex="0" class="overflow-x-auto rounded border border-hair">
      <table class="w-full border-collapse text-start">
        <thead>
          <tr class="border-b border-rule bg-tag">
            <th v-for="name in ['log.what', 'log.table', 'log.about', 'log.who', 'log.when']" :key="name" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(name) }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="entry in found.entries" :key="entry.id" class="border-b border-hair last:border-0 hover:bg-tag">
            <td class="px-3 py-1 whitespace-nowrap"><button type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline hover:text-accent-hover" @click="chosen = entry">{{ t(names[entry.action]) }}<span class="sr-only">: {{ about(entry).join(', ') }}</span></button></td>
            <td class="px-3 py-1"><bdi>{{ entry.table }}</bdi></td>
            <td class="max-w-80 min-w-24 px-3 py-1"><span class="line-clamp-2 wrap-anywhere"><template v-for="(name, i) in about(entry)" :key="i">{{ i ? ' – ' : '' }}<bdi>{{ name }}</bdi></template></span></td>
            <td class="px-3 py-1"><bdi>{{ entry.by }}</bdi></td>
            <td class="px-3 py-1 whitespace-nowrap"><time :datetime="entry.at">{{ moment(entry.at) }}</time></td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
  <StepControl v-model="before" :busy="loading" :older="!problem && found?.more ? found.entries.at(-1)!.id : undefined" />
  <AppDialog v-model:open="open" large :title="chosen ? t(names[chosen.action]) : ''">
    <dl v-if="chosen" class="grid gap-4 sm:grid-cols-3">
      <div><dt class="text-muted">{{ t('log.table') }}</dt><dd><bdi>{{ chosen.table }}</bdi></dd></div>
      <div><dt class="text-muted">{{ t('log.who') }}</dt><dd class="wrap-anywhere"><bdi>{{ chosen.by }}</bdi></dd></div>
      <div><dt class="text-muted">{{ t('log.when') }}</dt><dd>{{ moment(chosen.at) }}</dd></div>
      <div v-if="about(chosen).length === 1" class="sm:col-span-3"><dt class="text-muted">{{ t('log.about') }}</dt><dd class="wrap-anywhere"><bdi>{{ about(chosen)[0] }}</bdi></dd></div>
      <div v-if="chosen.detail.extends" class="sm:col-span-3"><dt class="text-muted">{{ t('log.extends') }}</dt><dd class="wrap-anywhere"><bdi>{{ chosen.detail.extends }}</bdi></dd></div>
      <div v-for="(name, field) in linked(chosen)" :key="field"><dt class="text-muted"><bdi>{{ field }}</bdi></dt><dd class="wrap-anywhere"><bdi>{{ name }}</bdi></dd></div>
      <div v-if="chosen.record" class="sm:col-span-3"><dt class="text-muted">{{ t('log.record') }}</dt><dd class="wrap-anywhere">{{ chosen.record }}</dd></div>
      <template v-for="(name, part) in { old: 'history.before', new: 'history.after', values: 'log.values', fields: 'log.fields' }" :key="part">
        <div v-if="chosen.detail[part] !== undefined" class="sm:col-span-3"><dt class="text-muted">{{ t(name) }}</dt><dd><pre dir="ltr" class="rounded bg-tag p-3 wrap-anywhere whitespace-pre-wrap">{{ text(chosen.detail[part]) }}</pre></dd></div>
      </template>
    </dl>
  </AppDialog>
</template>
