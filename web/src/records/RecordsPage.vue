<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { pageTitle } from '../app/title'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import ChoiceMenu from '../ui/ChoiceMenu.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { deleteList, findRecords, getForm, type Field, type Form, type SavedList } from './api'
import ColumnsDialog from './ColumnsDialog.vue'
import { useFields, usualColumns } from './fields'
import FilterDialog from './FilterDialog.vue'
import ListDialog from './ListDialog.vue'
import { join, read, split, type Sort } from './query'
import RecordDialog from './RecordDialog.vue'
import RecordEditor from './RecordEditor.vue'
import RecordList from './RecordList.vue'

// The records of one table. The address has all that was chosen, so it can be
// sent to someone or kept as a bookmark.
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const { standard } = useFields()
const table = computed(() => String(route.params.table))
const form = ref<Form>()
const problem = ref<string>()

async function load() {
  const name = table.value
  form.value = problem.value = undefined
  const { data, status } = await getForm(name)
  if (name !== table.value) return
  form.value = data
  if (data) pageTitle.value = data.label
  else problem.value = status === 404 || status === 403 ? t('records.gone') : t('error.text')
}
watch(table, load, { immediate: true })

const text = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : undefined)
const change = (query: LocationQueryRaw) => router.push({ query: { ...route.query, ...query } })
const list = computed(() => form.value?.lists.find((l) => l.id === text('list')))
const query = computed(() => split(text('query') ?? list.value?.query ?? ''))
const fields = computed(() => [...(form.value?.fields ?? []), ...standard.value])
const columns = computed(() => {
  const asked = text('columns')?.split(',') ?? list.value?.columns ?? []
  const seen = asked.filter((name) => !form.value?.hidden.includes(name))
  const names = seen.length ? seen : form.value ? usualColumns(form.value) : []
  // A saved list can have a field that is behind a reference, or that is gone.
  return names.map((name): Field => fields.value.find((f) => f.name === name) ?? { name, label: name, type: 'text' })
})
const page = computed({ get: () => Math.max(1, Math.trunc(Number(text('page'))) || 1), set: (n) => void change({ page: n > 1 ? n : undefined }) })
const conditions = computed(() => read(query.value.filter, fields.value)?.length)

const lists = computed(() => [{ value: '', label: t('records.all') }, ...(form.value?.lists ?? []).map(({ id, name }) => ({ value: id, label: name }))])
const chosen = computed({ get: () => list.value?.id ?? '', set: (id) => void router.push({ query: { list: id || undefined } }) })
/** Whether something else is shown than the list that is chosen. */
const altered = computed(() => text('query') !== undefined || text('columns') !== undefined)
const ask = (filter: string, sorts: readonly Sort[]) => change({ query: join(filter, sorts), page: undefined })

const version = ref(0)
const found = ref('')
const opened = computed(() => {
  const [, name, id] = /^([a-z0-9_]+)\/([0-9a-f]{32})$/.exec(text('open') ?? '') ?? []
  return name && id ? { table: name, id } : undefined
})
const show = (name?: string, id?: string) => change({ open: name && `${name}/${id}`, tab: undefined, from: undefined, part: undefined })
async function added(id: string) {
  version.value++
  await nextTick() // the dialog has to know that it is closed
  void show(table.value, id)
}

type Dialog = 'filter' | 'columns' | 'new' | 'save' | 'change' | 'delete'
const dialog = ref<Dialog>()
const isOpen = (name: Dialog) => computed({ get: () => dialog.value === name, set: (is) => (dialog.value = is ? name : undefined) })
const filtering = isOpen('filter')
const choosing = isOpen('columns')
const adding = isOpen('new')
const saving = isOpen('save')
const changing = isOpen('change')
const deleting = isOpen('delete')
const actions = computed(() => [
  { value: 'columns' as const, label: t('columns.title') },
  { value: 'save' as const, label: t('list.save') },
  ...(list.value && (!list.value.shared || session.user?.administrator)
    ? [{ value: 'change' as const, label: t('list.change') }, { value: 'delete' as const, label: t('list.delete') }] : []),
])
// Back and forward can change which list or table this is about.
watch(() => route.fullPath, () => (dialog.value = undefined))
async function saved(l: SavedList) {
  await load()
  await router.push({ query: { list: l.id } })
}
const busy = ref(false)
const failure = ref('')
watch(dialog, () => (failure.value = ''))
async function removeList() {
  if (busy.value || !list.value) return
  busy.value = true
  const { ok, error } = await deleteList(table.value, list.value.id)
  busy.value = false
  if (!ok) {
    failure.value = error?.message ?? t('error.connection')
    return
  }
  dialog.value = undefined
  await router.push({ query: {} })
  await load()
}
</script>

<template>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <template v-else-if="!form"><PageHeader :title="t('nav.records')" /><LoadingSpinner /></template>
  <template v-else>
    <PageHeader plain :title="form.label"><AppButton v-if="form.create" variant="primary" @click="adding = true">{{ t('action.create') }}</AppButton></PageHeader>
    <FormRow class="lg:grid-cols-[1fr_1fr_auto]!">
      <FormField :label="t('list.label')"><SelectInput v-model="chosen" :options="lists" /></FormField>
      <FormField :label="t('records.find')"><SearchInput :key="table" v-model="found" :search="findRecords(table)" @choose="show(table, $event.value); found = ''" /></FormField>
      <FormActions>
        <AppButton @click="filtering = true">{{ conditions ? t('filter.count', { count: conditions }) : t('filter.title') }}</AppButton>
        <AppButton v-if="altered" @click="router.push({ query: { list: route.query.list } })">{{ t('list.reset') }}</AppButton>
        <ChoiceMenu icon="more" :label="t('list.actions')" :options="actions" @choose="dialog = $event" />
      </FormActions>
    </FormRow>
    <RecordList v-model:page="page" :table="table" :label="form.label" :filter="query.filter" :sorts="query.sorts" :columns="columns" :version="version" @open="show" @sort="ask(query.filter, [$event])" />

    <FilterDialog v-model:open="filtering" :fields="fields" :filter="query.filter" @apply="ask($event, query.sorts)" />
    <ColumnsDialog v-model:open="choosing" :fields="fields" :columns="columns.map((c) => c.name)" @apply="change({ columns: $event.join() })" />
    <RecordEditor v-model:open="adding" :form="form" @saved="added" />
    <ListDialog v-model:open="saving" :table="table" :query="join(query.filter, query.sorts)" :columns="columns.map((c) => c.name)" @saved="saved" />
    <ListDialog v-if="list" v-model:open="changing" :list="list" :table="table" :query="join(query.filter, query.sorts)" :columns="columns.map((c) => c.name)" @saved="saved" />
    <AppDialog v-model:open="deleting" :busy="busy" :title="t('list.deleteQuestion')">
      <p class="wrap-anywhere"><bdi>{{ list?.name }}</bdi></p>
      <p class="mt-2">{{ t(list?.shared ? 'list.deleteShared' : 'list.deleteText') }}</p>
      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :aria-busy="busy" @click="removeList">{{ t(busy ? 'state.deleting' : 'action.delete') }}</AppButton>
      </template>
    </AppDialog>
    <RecordDialog :record="opened" @close="show()" @open="show" @changed="version++" />
  </template>
</template>
