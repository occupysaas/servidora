<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { catchFocus, pageHeading } from '../app/focus'
import { getForm, type Form, type Row } from '../records/api'
import { join, split, type Sort } from '../records/query'
import RecordDialog from '../records/RecordDialog.vue'
import RecordList from '../records/RecordList.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import TabList from '../ui/TabList.vue'
import TabPanel from '../ui/TabPanel.vue'
import { useTabs } from '../ui/tabs'
import AssignDialog from './AssignDialog.vue'
import { assign, columns, count, filterOf, usual, views, type View } from './queue'

// The open work of someone who works on tasks. The address has the view, the
// order, the page and the open record.
const { t, n } = useI18n()
const session = useSessionStore()
const route = useRoute()
const router = useRouter()
const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : '')
const change = (query: LocationQueryRaw) => router.push({ query: { ...route.query, ...query } })

const names = { mine: 'queue.mine', groups: 'queue.groups', overdue: 'queue.overdue' } as const
const counts = ref<Partial<Record<View, number>>>({})
const view = computed({ get: () => one('view'), set: (key) => void change({ view: key === 'mine' ? undefined : key, page: undefined }) })
const { active } = useTabs(() => views.map((key) => ({ key, label: counts.value[key] === undefined ? t(names[key]) : t('queue.count', { name: t(names[key]), count: n(counts.value[key]) }) })), view)
const page = computed({ get: () => Math.max(1, Math.trunc(Number(one('page'))) || 1), set: (to) => void change({ page: to > 1 ? to : undefined }) })
const sorts = computed<readonly Sort[]>(() => (one('sort') ? split(one('sort')).sorts : usual))
const sort = (by: Sort) => change({ sort: join('', [by]), page: undefined })

const form = ref<Form>()
const problem = ref('')
async function load() {
  problem.value = ''
  const { data, error } = await getForm('task')
  form.value = data
  if (!data) problem.value = error?.message ?? t('error.connection')
}
const shown = computed(() => columns.flatMap((name) => form.value?.fields.find((f) => f.name === name) ?? []))

// Overdue is about now, so the lists and the numbers use the same moment.
const now = ref(new Date())
const version = ref(0)
let running: AbortController | undefined
async function refresh() {
  now.value = new Date()
  version.value++
  running?.abort()
  const { signal } = (running = new AbortController())
  // The list that is shown says its own number.
  await Promise.all(views.filter((key) => key !== active.value).map(async (key) => {
    const found = await count(key, now.value, signal)
    if (!signal.aborted) counts.value[key] = found
  }))
}
/** The button that was pressed may be gone with its line. */
let acted = false
async function loaded(total: number) {
  counts.value[active.value as View] = total
  if (!acted) return
  acted = false
  await nextTick()
  void catchFocus(pageHeading)
}
// Others give and take work while the page is open.
// An open dialog keeps its line until it closes.
let missed = false
function back() {
  if (document.visibilityState !== 'visible') return
  if (giving.value) missed = true
  else void refresh()
}
function closed() {
  giving.value = undefined
  if (missed) void refresh()
  missed = false
}
onMounted(() => {
  void load()
  void refresh()
  document.addEventListener('visibilitychange', back)
})
onBeforeUnmount(() => {
  running?.abort()
  document.removeEventListener('visibilitychange', back)
})

const opened = computed(() => {
  const [, table, id] = /^([a-z0-9_]+)\/([0-9a-f]{32})$/.exec(one('open')) ?? []
  return table && id ? { table, id } : undefined
})
const show = (table?: string, id?: string) => change({ open: table && `${table}/${id}`, tab: undefined, from: undefined, part: undefined })

const giving = ref<Row>()
const busy = ref('')
const failure = ref('')
const done = ref('')
watch(active, () => {
  failure.value = done.value = ''
  closed()
})
const task = (row: Row) => row.number?.display_value || row.short_description?.display_value || t('records.unnamed')
/** Keeps a name in one piece among words that run the other way. */
const apart = (name: string) => `\u2068${name}\u2069`
const mine = (row: Row) => row.assigned_to?.value === session.user?.id
async function take(row: Row) {
  if (busy.value) return
  busy.value = row.sys_id!.value
  failure.value = done.value = ''
  const { done: ok, taken, gone, error } = await assign(row.sys_class_name!.value, row.sys_id!.value, row.assigned_to?.value ?? '', { assigned_to: session.user!.id })
  busy.value = ''
  if (taken) return lost(taken)
  if (gone) return ended()
  if (!ok) return void (failure.value = [error?.message ?? t('error.connection'), ...Object.values(error?.fields ?? {})].join(' '))
  done.value = t('queue.taken', { task: apart(task(row)) })
  acted = true
  await refresh()
}
function given() {
  if (giving.value) done.value = t('queue.given', { task: apart(task(giving.value)) })
  again('')
}
const lost = (by: string) => again(t('queue.lost', { person: apart(by) }))
const ended = () => again(t('queue.ended'))
/** Shows what is there now, after an action. */
function again(problem: string) {
  if (problem) done.value = ''
  failure.value = problem
  giving.value = undefined
  missed = false
  acted = true
  void refresh()
}
</script>

<template>
  <PageHeader :title="t('queue.title')"><AppButton :disabled="!form" @click="refresh">{{ t('queue.refresh') }}</AppButton></PageHeader>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!form" />
  <template v-else>
    <TabList class="mb-6" :label="t('queue.title')" />
    <div role="alert"><p v-if="failure" class="mb-4 font-bold text-accent">{{ failure }}</p></div>
    <div role="status"><p v-if="done" class="mb-4 font-bold wrap-anywhere">{{ done }}</p></div>
    <TabPanel v-for="key in views" :key="key" :tab="key">
      <RecordList v-if="active === key" v-model:page="page" table="task" :label="t(names[key])" :filter="filterOf(key, now)" :sorts="sorts" :columns="shown" :version="version" @open="show" @sort="sort" @loaded="loaded">
        <template #empty><EmptyState :title="t('queue.none')" quiet /></template>
        <template #actions="{ row }">
          <AppButton v-if="!mine(row)" :aria-label="t('queue.takeOne', { task: task(row) })" :aria-busy="busy === row.sys_id!.value" :disabled="!!busy && busy !== row.sys_id!.value" @click="take(row)">{{ t('queue.take') }}</AppButton>
          <AppButton :aria-label="t('queue.giveOne', { task: task(row) })" :disabled="!!busy" @click="giving = row">{{ t('queue.give') }}</AppButton>
        </template>
      </RecordList>
    </TabPanel>
    <AssignDialog :row="giving" @close="closed" @saved="given" @taken="lost" @gone="ended" />
    <RecordDialog :record="opened" @close="show()" @open="show" @changed="refresh" />
  </template>
</template>
