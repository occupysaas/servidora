<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { listTables, type Summary as TableSummary } from '../admin/api'
import { useCondition } from '../admin/condition'
import { getForm, type Field } from '../records/api'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import SelectInput from '../ui/SelectInput.vue'
import TabPanel from '../ui/TabPanel.vue'
import { deleteFlow, getFlow, listFlowRuns, updateFlow, type Flow, type FlowRunSummary, type FlowStep } from './api'
import FlowMetaDialog from './FlowMetaDialog.vue'
import RunDialog from './RunDialog.vue'
import StepEditor from './StepEditor.vue'
import StepList from './StepList.vue'
import { cloneSteps, countSteps, getBranch, MAX_FLOW_STEPS, MAX_NEST_DEPTH, moveStep, nextStepId, putStep, removeStep, type BranchPath } from './steps'

const runPageSize = 50
const props = defineProps<{ flowId?: string }>()
const tab = defineModel<string>('tab', { default: '' })
const emit = defineEmits<{ close: []; changed: [] }>()
const { t, n } = useI18n()
const { standard, moment } = useFields()

const open = computed({ get: () => !!props.flowId, set: (is) => { if (!is) emit('close') } })
const flow = ref<Flow>()
const fields = ref<Field[]>([])
const allTables = ref<TableSummary[]>([])
const draft = ref<FlowStep[]>([])
const problem = ref('')

const editingMeta = ref(false)
const deleting = ref(false)
const deleteError = ref('')
const savingSteps = ref(false)
const stepError = ref('')

const stepTarget = ref<{ path: BranchPath; index: number }>()
const stepOpen = computed({ get: () => !!stepTarget.value, set: (is) => { if (!is) stepTarget.value = undefined } })

const runStatus = ref('')
const runPage = ref(1)
const runs = ref<{ runs: FlowRunSummary[]; total: number }>()
const runsLoading = ref(false)
const runsProblem = ref('')
const chosenRunId = ref<string>()

const conditionFields = computed(() => [...fields.value, ...standard.value])
const { describe } = useCondition(() => conditionFields.value)
const dirty = computed(() => !!flow.value && JSON.stringify(draft.value) !== JSON.stringify(flow.value.steps))
const tabs = computed(() => (flow.value ? [{ key: 'steps', label: t('flow.tab.steps') }, { key: 'runs', label: t('flow.tab.runs') }] : []))

const extendsTask = (name: string): boolean => {
  const byName = new Map(allTables.value.map((tb) => [tb.name, tb]))
  let cur: string | undefined = name
  for (let i = 0; i < 20 && cur; i++) {
    if (cur === 'task') return true
    cur = byName.get(cur)?.extends
  }
  return false
}

const isTaskTable = computed(() => (flow.value ? extendsTask(flow.value.table) : false))
const taskTables = computed(() => {
  const found = allTables.value
    .filter((tb) => extendsTask(tb.name))
    .map((tb) => ({ value: tb.name, label: `${tb.label} (${tb.name})` }))
  return found.length ? found : [{ value: 'task', label: 'Task (task)' }]
})

const editingStep = computed(() => {
  if (!stepTarget.value) return undefined
  const branch = getBranch(draft.value, stepTarget.value.path)
  return branch[stepTarget.value.index]
})

const canNestAtTarget = computed(() => (stepTarget.value ? stepTarget.value.path.length + 1 < MAX_NEST_DEPTH : true))

let loadReq = 0
async function load(quiet = false) {
  const now = ++loadReq
  if (!quiet) flow.value = undefined
  problem.value = ''
  stepError.value = ''
  if (!props.flowId) return
  const [fRes, tRes] = await Promise.all([getFlow(props.flowId), listTables('', 0, 100)])
  if (now !== loadReq) return
  if (!fRes.data) {
    flow.value = undefined
    problem.value = fRes.error?.message ?? t('error.text')
    return
  }
  const formRes = await getForm(fRes.data.table)
  if (now !== loadReq) return
  flow.value = fRes.data
  draft.value = cloneSteps(fRes.data.steps)
  fields.value = formRes.data?.fields ?? []
  allTables.value = tRes.data?.tables ?? []
}

let runsAbort: AbortController | undefined
async function loadRuns() {
  if (!props.flowId) return
  runsAbort?.abort()
  const { signal } = (runsAbort = new AbortController())
  runsLoading.value = true
  runsProblem.value = ''
  const { data, error } = await listFlowRuns(props.flowId, runStatus.value, (runPage.value - 1) * runPageSize, runPageSize, signal)
  if (signal.aborted) return
  runsLoading.value = false
  if (data) runs.value = data
  else runsProblem.value = error?.message ?? t('error.text')
}

watch(() => props.flowId, () => {
  editingMeta.value = deleting.value = false
  stepTarget.value = undefined
  chosenRunId.value = undefined
  runStatus.value = ''
  runPage.value = 1
  runs.value = undefined
  void load()
}, { immediate: true })

watch([tab, runStatus, runPage], () => {
  if (props.flowId && tab.value === 'runs') void loadRuns()
})

function onEditStep(path: BranchPath, index: number) {
  stepTarget.value = { path, index }
}
function onDoneStep(step: FlowStep) {
  if (!stepTarget.value) return
  draft.value = putStep(draft.value, stepTarget.value.path, stepTarget.value.index, step)
}
function onMoveStep(path: BranchPath, from: number, to: number) {
  draft.value = moveStep(draft.value, path, from, to)
}
function onRemoveStep(path: BranchPath, index: number) {
  draft.value = removeStep(draft.value, path, index)
}

async function saveSteps() {
  if (!flow.value || savingSteps.value) return
  savingSteps.value = true
  stepError.value = ''
  const { data, error, status } = await updateFlow(flow.value.id, {
    name: flow.value.name,
    description: flow.value.description,
    table: flow.value.table,
    triggerEvent: flow.value.triggerEvent,
    triggerCondition: flow.value.triggerCondition,
    steps: draft.value,
    active: flow.value.active,
    revision: flow.value.revision,
  })
  savingSteps.value = false
  if (status === 409) {
    stepError.value = error?.message ?? t('error.text')
    return void load(true)
  }
  if (!data) {
    stepError.value = [error?.message ?? t('error.connection'), ...Object.values(error?.fields ?? {})].join(' ')
    return
  }
  flow.value = data
  draft.value = cloneSteps(data.steps)
  emit('changed')
}

function onMetaSaved(updated: Flow) {
  flow.value = updated
  draft.value = cloneSteps(updated.steps)
  emit('changed')
}

async function confirmDelete() {
  if (!flow.value || savingSteps.value) return
  savingSteps.value = true
  deleteError.value = ''
  const { ok, error } = await deleteFlow(flow.value.id)
  savingSteps.value = false
  if (!ok) {
    deleteError.value = error?.message ?? t('error.connection')
    return
  }
  deleting.value = false
  emit('changed')
  emit('close')
}

const statusOptions = computed(() => [
  { value: '', label: t('flow.allStatuses') },
  { value: 'running', label: t('flow.runStatus.running') },
  { value: 'waiting', label: t('flow.runStatus.waiting') },
  { value: 'completed', label: t('flow.runStatus.completed') },
  { value: 'failed', label: t('flow.runStatus.failed') },
  { value: 'cancelled', label: t('flow.runStatus.cancelled') },
])
</script>

<template>
  <AppDialog v-model:open="open" v-model:tab="tab" large :dirty="dirty" :busy="savingSteps" :title="flow?.name ?? t('flow.title')" :tabs="tabs">
    <template #title><bdi class="tracking-normal normal-case">{{ flow?.name ?? t('flow.title') }}</bdi></template>
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
      <AppButton @click="load()">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="!flow" />
    <template v-else>
      <TabPanel tab="steps">
        <div class="mb-4 flex flex-wrap items-center gap-2">
          <AppButton variant="primary" :disabled="!dirty" :aria-busy="savingSteps" @click="saveSteps">{{ t(savingSteps ? 'state.saving' : 'flow.saveSteps') }}</AppButton>
          <AppButton @click="editingMeta = true">{{ t('flow.edit') }}</AppButton>
          <AppButton variant="danger" @click="deleting = true">{{ t('action.delete') }}</AppButton>
          <span class="rounded bg-tag px-2 py-1 text-sm font-bold">{{ t(flow.active ? 'flow.statusActive' : 'flow.statusInactive') }}</span>
        </div>

        <section class="mb-4 rounded border border-hair bg-tag p-3">
          <p class="font-bold">{{ t('flow.triggerSummary', { table: flow.tableLabel || flow.table, event: t(`flow.trigger.${flow.triggerEvent}`) }) }}</p>
          <p v-if="flow.triggerCondition" class="mt-1 text-sm text-muted wrap-anywhere"><bdi>{{ describe(flow.triggerCondition) }}</bdi></p>
          <p v-if="flow.description" class="mt-1 text-sm text-muted wrap-anywhere"><bdi>{{ flow.description }}</bdi></p>
        </section>

        <div role="alert"><p v-if="stepError" class="mb-3 font-bold text-accent">{{ stepError }}</p></div>

        <StepList
          :steps="draft"
          :path="[]"
          :depth="1"
          :fields="fields"
          :condition-fields="conditionFields"
          :can-add="countSteps(draft) < MAX_FLOW_STEPS"
          @edit="onEditStep"
          @move="onMoveStep"
          @remove="onRemoveStep"
        />
      </TabPanel>

      <TabPanel tab="runs">
        <FormRow class="mb-4 sm:grid-cols-[16rem_auto]!">
          <FormField :label="t('flow.status')">
            <SelectInput :model-value="runStatus" :options="statusOptions" @update:model-value="runStatus = $event; runPage = 1" />
          </FormField>
          <FormActions>
            <AppButton :aria-busy="runsLoading" @click="loadRuns">{{ t('flow.refresh') }}</AppButton>
          </FormActions>
        </FormRow>

        <EmptyState v-if="runsProblem" :title="t('error.title')" :text="runsProblem">
          <AppButton @click="loadRuns">{{ t('error.retry') }}</AppButton>
        </EmptyState>
        <LoadingSpinner v-else-if="!runs" />
        <EmptyState v-else-if="!runs.runs.length" :title="t('flow.runsNone')" quiet />
        <div v-else :aria-busy="runsLoading">
          <div role="region" :aria-label="t('flow.tab.runs')" tabindex="0" class="overflow-x-auto rounded border border-hair">
            <table class="w-full border-collapse text-start">
              <thead>
                <tr class="border-b border-rule bg-tag">
                  <th v-for="col in ['flow.status', 'log.record', 'flow.stepsExecuted', 'log.who', 'flow.startedAt']" :key="col" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(col) }}</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="r in runs.runs" :key="r.id" class="border-b border-hair last:border-0 hover:bg-tag">
                  <td class="px-3 py-1 whitespace-nowrap">
                    <button type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline hover:text-accent-hover" @click="chosenRunId = r.id">
                      {{ t(`flow.runStatus.${r.status}`) }}
                    </button>
                  </td>
                  <td class="px-3 py-1 wrap-anywhere"><bdi>{{ r.recordId }}</bdi></td>
                  <td class="px-3 py-1">{{ n(r.stepsExecuted) }}</td>
                  <td class="px-3 py-1 wrap-anywhere"><bdi>{{ r.triggeredBy }}</bdi></td>
                  <td class="px-3 py-1 whitespace-nowrap"><time :datetime="r.startedAt">{{ moment(r.startedAt) }}</time></td>
                </tr>
              </tbody>
            </table>
          </div>
          <PageControl v-model="runPage" :size="runPageSize" :total="runs.total" />
        </div>
      </TabPanel>

      <FlowMetaDialog v-model:open="editingMeta" :flow="flow" @saved="onMetaSaved" @stale="load(true)" />
      <StepEditor
        v-model:open="stepOpen"
        :step="editingStep"
        :next-id="nextStepId(draft)"
        :fields="fields"
        :condition-fields="conditionFields"
        :is-task-table="isTaskTable"
        :task-tables="taskTables"
        :can-nest="canNestAtTarget"
        @done="onDoneStep"
      />
      <RunDialog :run-id="chosenRunId" @close="chosenRunId = undefined" @changed="loadRuns" />
      <AppDialog v-model:open="deleting" :busy="savingSteps" :title="t('flow.deleteQuestion')">
        <p class="wrap-anywhere">{{ t('flow.deleteText', { name: flow.name }) }}</p>
        <div role="alert"><p v-if="deleteError" class="mt-2 font-bold text-accent">{{ deleteError }}</p></div>
        <template #footer="{ close }">
          <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
          <AppButton variant="danger" :aria-busy="savingSteps" @click="confirmDelete">{{ t(savingSteps ? 'state.deleting' : 'action.delete') }}</AppButton>
        </template>
      </AppDialog>
    </template>
  </AppDialog>
</template>
