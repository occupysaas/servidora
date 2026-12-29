<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import { getRecords, type Field, type Row } from './api'
import { useFields } from './fields'
import { join, type Sort } from './query'

// One page of the records that fit a filter, as a table. The first column opens
// a record. A new `version` loads the page again.
const props = defineProps<{ table: string; label: string; filter: string; sorts?: readonly Sort[]; columns: readonly Field[]; version?: number }>()
const emit = defineEmits<{ open: [table: string, id: string]; sort: [sort: Sort]; loaded: [total: number] }>()
defineSlots<{ /** Buttons after the first column. */ actions?(line: { row: Row }): unknown; /** Instead of the usual text without records. */ empty?(): unknown }>()
const page = defineModel<number>('page', { required: true })
const { t } = useI18n()
const { show } = useFields()
const size = 50
const rows = ref<Row[]>()
const total = ref(0)
const problem = ref<string>()
const loading = ref(false)

let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  // What was there stays until the answer comes, so that the focus stays too.
  problem.value = undefined
  loading.value = true
  const { data, total: count, error } = await getRecords(props.table, {
    query: join(props.filter, props.sorts), fields: ['sys_id', 'sys_class_name', ...props.columns.map((c) => c.name)], limit: size, offset: (page.value - 1) * size,
  }, signal)
  if (signal.aborted) return
  loading.value = false
  total.value = count ?? 0
  // The last record of the last page may be gone.
  if (data && !data.length && page.value > 1) page.value = Math.max(1, Math.ceil(total.value / size))
  else if (data) {
    rows.value = data
    emit('loaded', total.value)
  }
  else problem.value = error?.message ?? t('error.text')
}
const wanted = computed(() => JSON.stringify([props.table, props.filter, props.sorts, props.columns.map((c) => c.name), page.value, props.version]))
watch(() => props.table, () => (rows.value = undefined))
watch(wanted, load, { immediate: true })
onBeforeUnmount(() => running?.abort())

const sorted = (field: Field) => (props.sorts?.[0]?.field === field.name ? (props.sorts[0].descending ? 'descending' : 'ascending') : undefined)
const order = (field: Field) => emit('sort', { field: field.name, descending: sorted(field) === 'ascending' })
const name = (row: Row) => (props.columns[0] && show(props.columns[0], row[props.columns[0].name])) || t('records.unnamed')
</script>

<template>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!rows || (loading && !rows.length)" />
  <slot v-else-if="!rows.length" name="empty"><EmptyState :title="t('records.none')" :text="filter ? t('records.noneText') : undefined" quiet /></slot>
  <div v-else class="relative" :aria-busy="loading">
    <div v-if="loading" class="absolute inset-x-0 top-14 z-10 flex justify-center"><LoadingSpinner class="rounded border border-rule bg-bg px-6 shadow-lg" /></div>
    <!-- Wide tables scroll by themselves, also with the keyboard. -->
    <div role="region" :aria-label="label" tabindex="0" class="overflow-x-auto rounded border border-hair">
      <table class="w-full border-collapse text-start">
        <thead>
          <tr data-sort-row class="border-b border-rule bg-tag">
            <template v-for="(field, i) in columns" :key="field.name">
            <th scope="col" :aria-sort="sorted(field)" class="p-0 text-start whitespace-nowrap">
              <button v-if="field.type !== 'journal'" type="button" class="flex min-h-11 w-full cursor-pointer items-center gap-1 px-3 font-bold hover:text-accent focus-visible:-outline-offset-3" @click="order(field)">
                <bdi>{{ field.label }}</bdi><span v-if="sorted(field)" aria-hidden="true">{{ sorted(field) === 'ascending' ? '▲' : '▼' }}</span>
              </button>
              <span v-else class="px-3"><bdi>{{ field.label }}</bdi></span>
            </th>
            <th v-if="i === 0 && $slots.actions" scope="col" class="px-3 text-start">{{ t('records.actions') }}</th>
            </template>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.sys_id!.value" class="border-b border-hair last:border-0 hover:bg-tag">
            <template v-for="(field, i) in columns" :key="field.name">
            <td class="max-w-80 min-w-24 px-3 py-1 align-top">
              <button v-if="i === 0" type="button" class="min-h-9 max-w-80 cursor-pointer text-start font-bold text-accent underline wrap-break-word hover:text-accent-hover" @click="emit('open', row.sys_class_name!.value, row.sys_id!.value)"><bdi>{{ name(row) }}</bdi></button>
              <div v-else class="py-1.5"><bdi :class="field.type === 'date_time' ? 'block' : 'line-clamp-2 wrap-anywhere'">{{ show(field, row[field.name]) }}</bdi></div>
            </td>
            <!-- Next to the name, so that they are in sight on a phone too. -->
            <td v-if="i === 0 && $slots.actions" class="px-3 py-1 align-top"><div class="flex gap-2 whitespace-nowrap max-sm:flex-col"><slot name="actions" :row="row" /></div></td>
            </template>
          </tr>
        </tbody>
      </table>
    </div>
    <PageControl v-model="page" :size="size" :total="total" />
  </div>
</template>
