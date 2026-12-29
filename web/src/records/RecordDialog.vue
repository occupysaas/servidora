<script setup lang="ts">
import { computed, defineAsyncComponent, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TabPanel from '../ui/TabPanel.vue'
import { deleteRecord, getActions, getForm, getRecord, type Actions, type Field, type Form, type Row } from './api'
import { isLong, partsOf, useFields, usualColumns } from './fields'
import FilesSection from './FilesSection.vue'
import HistoryList from './HistoryList.vue'
import JournalSection from './JournalSection.vue'
import RecordEditor from './RecordEditor.vue'
import RecordList from './RecordList.vue'

// One record with its fields, and the records that point to it. The address has
// the tab and what is chosen there, so that going back leads to the same place.
const props = defineProps<{ record?: { table: string; id: string } }>()
const RequestDetails = defineAsyncComponent(() => import('../requests/RequestDetails.vue'))
const ChangeDetails = defineAsyncComponent(() => import('../changes/ChangeDetails.vue'))
const ProblemDetails = defineAsyncComponent(() => import('../problems/ProblemDetails.vue'))
const ItemMap = defineAsyncComponent(() => import('../cmdb/ItemMap.vue'))
const IncidentArticles = defineAsyncComponent(() => import('../sophidora/IncidentArticles.vue'))
const GidoraIssues = defineAsyncComponent(() => import('../gidora/GidoraIssues.vue'))
const TaskSlas = defineAsyncComponent(() => import('../sla/TaskSlas.vue'))
const emit = defineEmits<{ close: []; open: [table: string, id: string]; changed: [] }>()
const { t } = useI18n()
const { show, standard } = useFields()
const open = computed({ get: () => !!props.record, set: (is) => { if (!is) emit('close') } })
const route = useRoute()
const router = useRouter()
const text = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : '')
const change = (query: LocationQueryRaw) => void router.replace({ query: { ...route.query, ...query } })
// A dialog that closes empties its tab. The page takes care of the address then.
const tab = computed({ get: () => text('tab'), set: (key) => { if (key) change({ tab: key === 'details' ? undefined : key }) } })
const loaded = ref<{ form: Form; row: Row; can: Actions }>()
const problem = ref<string>()

const editing = ref(false)
const deleting = ref(false)
const activityVersion = ref(0)
/** Comments that aren't posted yet, by record. They stay while someone looks at another one. */
const drafts = ref<Record<string, Record<string, string>>>({})
const key = computed(() => (props.record ? `${props.record.table}/${props.record.id}` : ''))
const draft = computed({ get: () => drafts.value[key.value] ?? {}, set: (of) => (drafts.value = { ...drafts.value, [key.value]: of }) })
const unsent = computed(() => Object.values(drafts.value).some((of) => Object.values(of).some((text) => text.trim())))
let request = 0
async function load() {
  const now = ++request
  const at = props.record
  loaded.value = problem.value = undefined
  if (!at) return
  let [form, row, can] = await Promise.all([getForm(at.table), getRecord(at.table, at.id), getActions(at.table, at.id)])
  // The record can belong to a table that extends the one it was found in.
  if (can.data && can.data.table !== at.table) [form, row] = await Promise.all([getForm(can.data.table), getRecord(can.data.table, at.id)])
  if (now !== request) return
  if (form.data && row.data && can.data) loaded.value = { form: form.data, row: row.data, can: can.data }
  else problem.value = [form, row, can].some((r) => r.status === 404 || r.status === 403) ? t('record.gone') : t('error.text')
}
watch(() => props.record && `${props.record.table}/${props.record.id}`, () => {
  editing.value = deleting.value = false
  if (!props.record) drafts.value = {}
  void load()
}, { immediate: true })

const title = computed(() => (loaded.value ? `${loaded.value.form.label}: ${loaded.value.can.title}` : t('record.title')))
/** Only items have relationships. */
const mapped = computed(() => !!loaded.value?.form.related.some((r) => r.table === 'cmdb_rel_ci' && r.field === 'parent'))
const isA = (name: string) => !!loaded.value && [loaded.value.can.table, ...loaded.value.can.extends].includes(name)
const isIncident = computed(() => isA('incident'))
/** Tasks and tables that extend task can carry service level targets. */
const hasSlas = computed(() => !!loaded.value?.form.related.some((r) => r.table === 'task_sla' && r.field === 'task'))
const tabs = computed(() => (loaded.value ? [
  { key: 'details', label: t('record.details') },
  ...(hasSlas.value ? [{ key: 'slas', label: t('sla.title') }] : []),
  ...(mapped.value ? [{ key: 'map', label: t('map.title') }] : []),
  ...(isIncident.value ? [{ key: 'articles', label: t('articles.title') }] : []),
  ...(loaded.value.form.related.length ? [{ key: 'related', label: t('record.related') }] : []),
  { key: 'history', label: t('history.title') },
] : []))
const hasJournal = computed(() => !!loaded.value?.form.fields.some((f) => f.type === 'journal'))
const parts = computed(() => {
  if (!loaded.value) return []
  return [...partsOf(loaded.value.form, (f) => f.type !== 'journal'), { label: '', fields: standard.value }]
})
const target = (f: Field) => (f.type === 'reference' && f.table && loaded.value?.row[f.name]?.display_value ? { table: f.table, id: loaded.value.row[f.name]!.value } : undefined)

// The records that point to this one, for one field of one table at a time.
const sources = computed(() => (loaded.value?.form.related ?? []).map((r) => ({ value: `${r.table}.${r.field}`, label: `${r.label}: ${r.fieldLabel}` })))
const related = ref<Form>()
const relatedFailed = ref(false)
const source = computed({
  get: () => (sources.value.find((s) => s.value === text('from')) ?? sources.value[0])?.value ?? '',
  set: (from) => change({ from, part: undefined }),
})
const page = computed({ get: () => Math.max(1, Math.trunc(Number(text('part'))) || 1), set: (n) => change({ part: n > 1 ? n : undefined }) })
async function loadRelated() {
  const [table] = source.value.split('.')
  related.value = undefined
  relatedFailed.value = false
  if (tab.value !== 'related' || !table) return
  const { data } = await getForm(table)
  if (source.value.split('.')[0] !== table) return
  related.value = data
  relatedFailed.value = !data
}
watch([source, tab], loadRelated, { immediate: true })
const relatedColumns = computed(() => usualColumns(related.value!).map((name) => [...related.value!.fields, ...standard.value].find((f) => f.name === name)).filter((f) => f !== undefined))

function saved() {
  activityVersion.value++
  emit('changed')
  void load()
}
const busy = ref(false)
const deleteProblem = ref('')
watch(deleting, () => (deleteProblem.value = ''))
async function remove() {
  if (busy.value || !loaded.value) return
  busy.value = true
  const { ok, error } = await deleteRecord(loaded.value.form.name, props.record!.id)
  busy.value = false
  if (!ok) {
    deleteProblem.value = error?.message ?? t('error.connection')
    return
  }
  deleting.value = false
  emit('changed')
  emit('close')
}
</script>

<template>
  <AppDialog v-model:open="open" v-model:tab="tab" :dirty="unsent" large :title="title" :tabs="tabs">
    <template #title><bdi class="tracking-normal normal-case">{{ title }}</bdi></template>
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!loaded" />
    <template v-else>
      <TabPanel tab="details">
        <div v-if="loaded.can.write || loaded.can.delete" class="mb-4 flex flex-wrap gap-2">
          <AppButton v-if="loaded.can.write" variant="primary" @click="editing = true">{{ t('action.edit') }}</AppButton>
          <AppButton v-if="loaded.can.delete" variant="danger" @click="deleting = true">{{ t('action.delete') }}</AppButton>
        </div>
        <ChangeDetails v-if="loaded.can.table === 'change_request'" :id="record!.id" :form="loaded.form" @moved="saved" @open="(table, id) => emit('open', table, id)" />
        <GidoraIssues v-if="isA('incident') || isA('problem')" :table="loaded.can.table" :id="record!.id" :row="loaded.row" />
        <ProblemDetails v-if="loaded.can.table === 'problem'" :id="record!.id" :form="loaded.form" :row="loaded.row" @moved="saved" @open="(table, id) => emit('open', table, id)" />
        <section v-for="(part, i) in parts" :key="i">
        <h3 v-if="part.label" class="mb-3 border-b border-hair pb-1 text-lg font-bold"><bdi>{{ part.label }}</bdi></h3>
        <dl class="mb-6 grid gap-x-6 gap-y-4 sm:grid-cols-2 lg:grid-cols-3">
          <div v-for="f in part.fields" :key="f.name" class="min-w-0" :class="{ 'sm:col-span-full': isLong(f) }">
            <dt class="text-muted"><bdi>{{ f.label }}</bdi></dt>
            <dd class="wrap-anywhere whitespace-pre-wrap" dir="auto"><button v-if="target(f)" type="button" class="min-h-6 cursor-pointer text-start text-accent underline hover:text-accent-hover" @click="emit('open', target(f)!.table, target(f)!.id)">{{ show(f, loaded.row[f.name]) }}</button><template v-else>{{ show(f, loaded.row[f.name]) || '–' }}</template></dd>
          </div>
        </dl>
        </section>
        <RequestDetails v-if="['sc_request', 'sc_req_item', 'sc_task'].includes(loaded.can.table)" :id="record!.id" inside @open="(table, id) => emit('open', table, id)" />
        <JournalSection v-if="hasJournal" v-model:drafts="draft" :table="loaded.form.name" :id="record!.id" :version="activityVersion" @changed="emit('changed')" />
        <FilesSection :table="loaded.form.name" :id="record!.id" :version="activityVersion" @changed="emit('changed')" />
      </TabPanel>
      <TabPanel v-if="hasSlas" tab="slas"><TaskSlas v-if="tab === 'slas'" :id="record!.id" /></TabPanel>
      <TabPanel v-if="mapped" tab="map"><ItemMap v-if="tab === 'map'" :id="record!.id" @open="(table, id) => emit('open', table, id)" /></TabPanel>
      <TabPanel v-if="isIncident" tab="articles"><IncidentArticles v-if="tab === 'articles'" :id="record!.id" /></TabPanel>
      <TabPanel v-if="loaded.form.related.length" tab="related">
        <FormField class="max-w-md" :label="t('record.relatedFrom')"><SelectInput v-model="source" :options="sources" /></FormField>
        <EmptyState v-if="relatedFailed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="loadRelated">{{ t('error.retry') }}</AppButton></EmptyState>
        <LoadingSpinner v-else-if="!related" />
        <RecordList v-else v-model:page="page" :table="related.name" :label="related.label" :filter="`${source.split('.')[1]}=${record!.id}`" :columns="relatedColumns" @open="(table, id) => emit('open', table, id)" />
      </TabPanel>
      <TabPanel tab="history"><HistoryList v-if="tab === 'history'" :form="loaded.form" :id="record!.id" /></TabPanel>
      <RecordEditor v-model:open="editing" :form="loaded.form" :record="loaded.row" @saved="saved" />
      <AppDialog v-model:open="deleting" :busy="busy" :title="t('record.deleteQuestion')">
        <p class="wrap-anywhere"><bdi>{{ title }}</bdi></p>
        <p class="mt-2">{{ t('record.deleteText') }}</p>
        <div role="alert"><p v-if="deleteProblem" class="mt-2 font-bold text-accent">{{ deleteProblem }}</p></div>
        <template #footer="{ close }">
          <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
          <AppButton variant="danger" :aria-busy="busy" @click="remove">{{ t(busy ? 'state.deleting' : 'action.delete') }}</AppButton>
        </template>
      </AppDialog>
    </template>
  </AppDialog>
</template>
