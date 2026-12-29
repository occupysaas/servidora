<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { findTaskTables } from '../admin/api'
import { useCondition } from '../admin/condition'
import { focusError } from '../app/focus'
import type { Rule as ApprovalRule } from '../approvals/api'
import type { Field } from '../records/api'
import FilterDialog from '../records/FilterDialog.vue'
import RecordInput from '../records/RecordInput.vue'
import ValueInput from '../records/ValueInput.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import type { ConditionCheck, FlowStep, RejectAction, StepKind, WaitKind } from './api'

// Adds or edits one declarative flow step.
const props = defineProps<{
  step?: FlowStep
  nextId: string
  fields: readonly Field[]
  conditionFields: readonly Field[]
  isTaskTable: boolean
  canNest: boolean
}>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ done: [step: FlowStep] }>()
const { t } = useI18n()
const id = useId()
const { describe } = useCondition(() => props.conditionFields)

const writableFields = computed(() => props.fields.filter((f) => f.type !== 'journal'))

const name = ref('')
const kind = ref<StepKind>('update_record')
const field = ref('')
const value = ref('')
const taskTable = ref('task')
const shortDescription = ref('')
const description = ref('')
const assignmentGroup = ref('')
const assignedTo = ref('')
const priority = ref('')
const waitForClose = ref(false)
const approvalWho = ref<ApprovalRule['who']>('manager')
const approvalId = ref('')
const approvalEveryone = ref(false)
const onReject = ref<RejectAction>('stop')
const check = ref<ConditionCheck>('record')
const condition = ref('')
const approvalOutcome = ref<'approved' | 'rejected'>('approved')
const waitKind = ref<WaitKind>('condition')
const durationMinutes = ref('15')

const filtering = ref(false)
const problems = ref<Record<string, string>>({})

const kindOptions = computed(() => {
  const opts: { value: StepKind; label: string }[] = [
    { value: 'update_record', label: t('flow.stepKind.update_record') },
    { value: 'create_task', label: t('flow.stepKind.create_task') },
  ]
  if (props.isTaskTable) opts.push({ value: 'approval', label: t('flow.stepKind.approval') })
  if (props.canNest) opts.push({ value: 'condition', label: t('flow.stepKind.condition') })
  opts.push({ value: 'wait', label: t('flow.stepKind.wait') })
  return opts
})

const selectedField = computed(() => writableFields.value.find((f) => f.name === field.value))
const grouped = computed(() => approvalWho.value === 'group' || (approvalWho.value === 'manager' && !!approvalId.value))
const priorityOptions = computed(() => [
  { value: '', label: '–' },
  { value: '1', label: '1' },
  { value: '2', label: '2' },
  { value: '3', label: '3' },
  { value: '4', label: '4' },
])

watch(open, (is) => {
  if (!is) return
  problems.value = {}
  const s = props.step
  name.value = s?.name ?? ''
  kind.value = s?.kind ?? 'update_record'
  field.value = s?.field ?? writableFields.value[0]?.name ?? ''
  value.value = s?.value ?? ''
  taskTable.value = s?.taskTable ?? 'task'
  shortDescription.value = s?.shortDescription ?? ''
  description.value = s?.description ?? ''
  assignmentGroup.value = s?.assignmentGroup ?? ''
  assignedTo.value = s?.assignedTo ?? ''
  priority.value = s?.priority ?? ''
  waitForClose.value = !!s?.waitForClose
  approvalWho.value = s?.approval?.who ?? 'manager'
  approvalId.value = s?.approval?.id ?? ''
  approvalEveryone.value = !!s?.approval?.everyone
  onReject.value = s?.onReject ?? 'stop'
  check.value = s?.check ?? 'record'
  condition.value = s?.condition ?? ''
  approvalOutcome.value = s?.approvalOutcome ?? 'approved'
  waitKind.value = s?.waitKind ?? 'condition'
  durationMinutes.value = String(s?.durationMinutes ?? 15)
}, { immediate: true })

watch(field, (now, was) => {
  if (open.value && was && now !== was) value.value = ''
})

watch(approvalWho, (now, was) => {
  if (open.value && was && now !== was) {
    approvalId.value = ''
    approvalEveryone.value = false
  }
})

function submit() {
  const err: Record<string, string> = {}
  const trimmedName = name.value.trim()
  if (!trimmedName) err.name = t('record.missing')

  const built: FlowStep = { id: props.step?.id ?? props.nextId, name: trimmedName, kind: kind.value }
  switch (kind.value) {
    case 'update_record':
      if (!field.value) err.field = t('record.missing')
      if (selectedField.value?.type === 'yes_no' && !value.value) err.value = t('record.missing')
      built.field = field.value
      built.value = value.value
      break
    case 'create_task':
      if (!shortDescription.value.trim()) err.shortDescription = t('record.missing')
      built.taskTable = taskTable.value || 'task'
      built.shortDescription = shortDescription.value.trim()
      if (description.value.trim()) built.description = description.value.trim()
      if (assignmentGroup.value) built.assignmentGroup = assignmentGroup.value
      if (assignedTo.value) built.assignedTo = assignedTo.value
      if (priority.value) built.priority = priority.value
      if (waitForClose.value) built.waitForClose = true
      break
    case 'approval':
      if ((approvalWho.value === 'person' || approvalWho.value === 'group') && !approvalId.value) err.approvalId = t('record.missing')
      built.approval = {
        who: approvalWho.value,
        ...(approvalId.value ? { id: approvalId.value } : {}),
        ...(grouped.value && approvalEveryone.value ? { everyone: true } : {}),
      }
      built.onReject = onReject.value
      break
    case 'condition':
      built.check = check.value
      if (check.value === 'record') {
        if (!condition.value.trim()) err.condition = t('record.missing')
        built.condition = condition.value.trim()
      } else {
        built.approvalOutcome = approvalOutcome.value
      }
      built.thenSteps = props.step?.kind === 'condition' ? (props.step.thenSteps ?? []) : []
      built.elseSteps = props.step?.kind === 'condition' ? (props.step.elseSteps ?? []) : []
      break
    case 'wait':
      built.waitKind = waitKind.value
      if (waitKind.value === 'condition') {
        if (!condition.value.trim()) err.condition = t('record.missing')
        built.condition = condition.value.trim()
      } else {
        const mins = Number.parseInt(durationMinutes.value, 10)
        if (!Number.isFinite(mins) || mins < 1 || mins > 525600 || String(mins) !== durationMinutes.value.trim()) {
          err.durationMinutes = t('flow.durationInvalid')
        }
        built.durationMinutes = mins
      }
      break
  }

  problems.value = err
  if (Object.keys(err).length > 0) return focusError(`#${id}`)
  emit('done', built)
  open.value = false
}
</script>

<template>
  <AppDialog v-model:open="open" :title="t(step ? 'flow.stepEdit' : 'flow.stepNew')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('flow.stepName')" :error="problems.name">
        <TextInput v-model="name" dir="auto" autocomplete="off" />
      </FormField>
      <FormField :label="t('flow.stepType')">
        <SelectInput :model-value="kind" :options="kindOptions" @update:model-value="kind = $event as StepKind" />
      </FormField>

      <template v-if="kind === 'update_record'">
        <FormField :label="t('filter.field')" :error="problems.field">
          <SelectInput v-model="field" :options="writableFields.map((f) => ({ value: f.name, label: f.label }))" />
        </FormField>
        <FormField v-if="selectedField" :label="t('filter.value')" :error="problems.value">
          <ValueInput :key="selectedField.name" v-model="value" :field="selectedField" optional />
        </FormField>
      </template>

      <template v-else-if="kind === 'create_task'">
        <FormField :label="t('flow.taskTable')">
          <SearchInput v-model="taskTable" :options="[{ value: taskTable, label: taskTable }]" :search="findTaskTables" />
        </FormField>
        <FormField :label="t('step.label')" :hint="t('flow.templateHint')" :error="problems.shortDescription">
          <TextInput v-model="shortDescription" dir="auto" autocomplete="off" />
        </FormField>
        <FormField :label="t('step.description')">
          <TextArea v-model="description" dir="auto" />
        </FormField>
        <FormField :label="t('step.group')">
          <RecordInput v-if="open" v-model="assignmentGroup" table="sys_user_group" :name="step?.assignmentGroupName" clearable />
        </FormField>
        <FormField :label="t('flow.assignedTo')">
          <RecordInput v-if="open" v-model="assignedTo" table="sys_user" :name="step?.assignedToName" clearable />
        </FormField>
        <FormField :label="t('flow.priority')">
          <SelectInput v-model="priority" :options="priorityOptions" />
        </FormField>
        <CheckBox v-model="waitForClose" :label="t('flow.waitForClose')" :hint="t('flow.waitForCloseHint')" />
      </template>

      <template v-else-if="kind === 'approval'">
        <FormField :label="t('approval.approver')">
          <SelectInput
            :model-value="approvalWho"
            :options="[
              { value: 'manager', label: t('approval.manager') },
              { value: 'person', label: t('approval.person') },
              { value: 'group', label: t('approval.group') },
            ]"
            @update:model-value="approvalWho = $event as ApprovalRule['who']"
          />
        </FormField>
        <FormField
          v-if="open"
          :key="approvalWho"
          :label="t(approvalWho === 'manager' ? 'approval.fallback' : approvalWho === 'person' ? 'approval.person' : 'approval.group')"
          :hint="approvalWho === 'manager' ? t('approval.fallbackHint') : ''"
          :error="problems.approvalId"
        >
          <RecordInput
            v-model="approvalId"
            :table="approvalWho === 'person' ? 'sys_user' : 'sys_user_group'"
            :name="approvalWho === step?.approval?.who ? step?.approval?.name : undefined"
            clearable
          />
        </FormField>
        <CheckBox v-if="grouped" v-model="approvalEveryone" :label="t('approval.everyone')" :hint="t('approval.everyoneHint')" />
        <FormField :label="t('flow.onReject')">
          <SelectInput
            :model-value="onReject"
            :options="[
              { value: 'stop', label: t('flow.onReject.stop') },
              { value: 'continue', label: t('flow.onReject.continue') },
            ]"
            @update:model-value="onReject = $event as RejectAction"
          />
        </FormField>
      </template>

      <template v-else-if="kind === 'condition'">
        <FormField :label="t('flow.conditionCheck')">
          <SelectInput
            :model-value="check"
            :options="[
              { value: 'record', label: t('flow.check.record') },
              { value: 'last_approval', label: t('flow.check.last_approval') },
            ]"
            @update:model-value="check = $event as ConditionCheck"
          />
        </FormField>
        <div v-if="check === 'record'" class="mb-4">
          <p class="font-bold">{{ t('rule.condition') }}</p>
          <p class="mb-2 wrap-anywhere text-muted"><bdi>{{ condition ? describe(condition) : t('flow.noCondition') }}</bdi></p>
          <AppButton @click="filtering = true">{{ t('rule.setCondition') }}</AppButton>
          <p v-if="problems.condition" class="mt-1 font-bold text-accent">{{ problems.condition }}</p>
        </div>
        <FormField v-else :label="t('flow.approvalOutcome')">
          <SelectInput
            :model-value="approvalOutcome"
            :options="[
              { value: 'approved', label: t('approval.state.approved') },
              { value: 'rejected', label: t('approval.state.rejected') },
            ]"
            @update:model-value="approvalOutcome = $event as 'approved' | 'rejected'"
          />
        </FormField>
      </template>

      <template v-else-if="kind === 'wait'">
        <FormField :label="t('flow.waitKind')">
          <SelectInput
            :model-value="waitKind"
            :options="[
              { value: 'condition', label: t('flow.wait.condition') },
              { value: 'duration', label: t('flow.wait.duration') },
            ]"
            @update:model-value="waitKind = $event as WaitKind"
          />
        </FormField>
        <div v-if="waitKind === 'condition'" class="mb-4">
          <p class="font-bold">{{ t('rule.condition') }}</p>
          <p class="mb-2 wrap-anywhere text-muted"><bdi>{{ condition ? describe(condition) : t('flow.noCondition') }}</bdi></p>
          <AppButton @click="filtering = true">{{ t('rule.setCondition') }}</AppButton>
          <p v-if="problems.condition" class="mt-1 font-bold text-accent">{{ problems.condition }}</p>
        </div>
        <FormField v-else :label="t('flow.durationMinutes')" :error="problems.durationMinutes">
          <TextInput v-model="durationMinutes" inputmode="numeric" autocomplete="off" />
        </FormField>
      </template>
    </form>
    <FilterDialog v-model:open="filtering" :fields="conditionFields" :filter="condition" @apply="condition = $event" />
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary">{{ t('action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
