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
import { listTables, type Summary } from './api'
import TableDialog from './TableDialog.vue'
import TableEditor from './TableEditor.vue'

// All tables, for administrators. The address has the open table and its tab.
const size = 50
const { t, n } = useI18n()
const route = useRoute()
const router = useRouter()
const text = ref('')
const page = ref(1)
const found = ref<{ tables: Summary[]; total: number }>()
const problem = ref('')
const loading = ref(false)
const creating = ref(false)
const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : undefined)
const change = (query: LocationQueryRaw) => ({ query: { ...route.query, ...query } })
const show = (table?: string) => void router.push(change({ open: table, tab: undefined }))
const tab = computed({ get: () => one('tab') ?? '', set: (key) => { if (key && one('open')) void router.replace(change({ tab: key === 'fields' ? undefined : key })) } })

let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  problem.value = ''
  loading.value = true
  const { data, error } = await listTables(text.value.trim(), (page.value - 1) * size, size, signal)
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
  <PageHeader :title="t('tables.title')"><AppButton variant="primary" @click="creating = true">{{ t('action.create') }}</AppButton></PageHeader>
  <FormField class="max-w-sm" :label="t('home.find')"><TextInput v-model="text" type="search" autocomplete="off" /></FormField>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <p v-else-if="!found.tables.length" role="status">{{ t('picker.none') }}</p>
  <div v-else :aria-busy="loading">
    <div role="region" :aria-label="t('tables.title')" tabindex="0" class="overflow-x-auto rounded border border-hair">
      <table class="w-full border-collapse text-start">
        <thead><tr class="border-b border-rule bg-tag"><th v-for="name in ['table.label', 'table.name', 'table.extends', 'table.ownFields', 'field.notes']" :key="name" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(name) }}</th></tr></thead>
        <tbody>
          <tr v-for="table in found.tables" :key="table.name" class="border-b border-hair last:border-0 hover:bg-tag">
            <td class="min-w-32 px-3 py-1"><button type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline wrap-break-word hover:text-accent-hover" @click="show(table.name)"><bdi>{{ table.label }}</bdi></button></td>
            <td class="px-3 py-1"><bdi>{{ table.name }}</bdi></td>
            <td class="px-3 py-1"><bdi>{{ table.extends ?? '–' }}</bdi></td>
            <td class="px-3 py-1">{{ n(table.fields) }}</td>
            <td class="px-3 py-1">{{ table.hidden ? t('table.isHidden') : '' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <PageControl v-model="page" :size="size" :total="found.total" />
  </div>
  <TableEditor v-model:open="creating" @saved="(table) => { void load(); show(table.name) }" />
  <TableDialog v-model:tab="tab" :name="one('open')" @close="show()" @open="show" @changed="load" />
</template>
