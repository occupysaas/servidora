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
const props = defineProps<{ table: string; label: string; filter: string; sort?: Sort; columns: readonly Field[]; version?: number }>()
const emit = defineEmits<{ open: [table: string, id: string]; sort: [sort: Sort] }>()
const page = defineModel<number>('page', { required: true })
const { t } = useI18n()
const { show } = useFields()
const size = 50
const rows = ref<Row[]>()
const total = ref(0)
const problem = ref<string>()

let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  rows.value = problem.value = undefined
  const { data, total: count, error } = await getRecords(props.table, {
    query: join(props.filter, props.sort), fields: ['sys_id', 'sys_class_name', ...props.columns.map((c) => c.name)], limit: size, offset: (page.value - 1) * size,
  }, signal)
  if (signal.aborted) return
  total.value = count ?? 0
  // The last record of the last page may be gone.
  if (data && !data.length && page.value > 1) page.value = Math.max(1, Math.ceil(total.value / size))
  else if (data) rows.value = data
  else problem.value = error?.message ?? t('error.text')
}
const wanted = computed(() => JSON.stringify([props.table, props.filter, props.sort, props.columns.map((c) => c.name), page.value, props.version]))
watch(wanted, load, { immediate: true })
onBeforeUnmount(() => running?.abort())

const sorted = (field: Field) => (props.sort?.field === field.name ? (props.sort.descending ? 'descending' : 'ascending') : undefined)
const order = (field: Field) => emit('sort', { field: field.name, descending: sorted(field) === 'ascending' })
const name = (row: Row) => (props.columns[0] && show(props.columns[0], row[props.columns[0].name])) || t('records.unnamed')
</script>

<template>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!rows" />
  <EmptyState v-else-if="!rows.length" :title="t('records.none')" :text="filter ? t('records.noneText') : undefined" quiet />
  <template v-else>
    <!-- Wide tables scroll by themselves, also with the keyboard. -->
    <div role="region" :aria-label="label" tabindex="0" class="overflow-x-auto rounded border border-hair">
      <table class="w-full border-collapse text-start">
        <thead>
          <tr data-sort-row class="border-b border-rule bg-tag">
            <th v-for="field in columns" :key="field.name" scope="col" :aria-sort="sorted(field)" class="p-0 text-start whitespace-nowrap">
              <button v-if="field.type !== 'journal'" type="button" class="flex min-h-11 w-full cursor-pointer items-center gap-1 px-3 font-bold hover:text-accent focus-visible:-outline-offset-3" @click="order(field)">
                <bdi>{{ field.label }}</bdi><span v-if="sorted(field)" aria-hidden="true">{{ sorted(field) === 'ascending' ? '▲' : '▼' }}</span>
              </button>
              <span v-else class="px-3"><bdi>{{ field.label }}</bdi></span>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.sys_id!.value" class="border-b border-hair last:border-0 hover:bg-tag">
            <td v-for="(field, i) in columns" :key="field.name" class="max-w-80 min-w-24 px-3 py-1 align-top">
              <button v-if="i === 0" type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline wrap-anywhere hover:text-accent-hover" @click="emit('open', row.sys_class_name!.value, row.sys_id!.value)"><bdi>{{ name(row) }}</bdi></button>
              <bdi v-else class="line-clamp-2 py-1.5 wrap-anywhere">{{ show(field, row[field.name]) }}</bdi>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <PageControl v-model="page" :size="size" :total="total" />
  </template>
</template>
