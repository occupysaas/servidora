<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useCondition } from '../admin/condition'
import type { Field } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import IconButton from '../ui/IconButton.vue'
import type { FlowStep } from './api'
import { MAX_NEST_DEPTH, type BranchPath } from './steps'

defineOptions({ name: 'StepList' })

const props = defineProps<{
  steps: readonly FlowStep[]
  path: BranchPath
  depth: number
  fields: readonly Field[]
  conditionFields: readonly Field[]
  canAdd: boolean
}>()

const emit = defineEmits<{
  edit: [path: BranchPath, index: number]
  move: [path: BranchPath, from: number, to: number]
  remove: [path: BranchPath, index: number]
}>()

const { t } = useI18n()
const { describe } = useCondition(() => props.conditionFields)

function fieldLabel(name?: string) {
  if (!name) return ''
  return props.fields.find((f) => f.name === name)?.label ?? name
}

function summarize(step: FlowStep): string {
  switch (step.kind) {
    case 'update_record':
      return t('flow.summary.update', { field: fieldLabel(step.field), value: step.value || '–' })
    case 'create_task':
      return step.waitForClose
        ? t('flow.summary.taskWait', { table: step.taskTable || 'task', title: step.shortDescription || '' })
        : t('flow.summary.task', { table: step.taskTable || 'task', title: step.shortDescription || '' })
    case 'approval':
      return t('flow.summary.approval', { who: t(`approval.${step.approval?.who ?? 'manager'}`) })
    case 'condition':
      return step.check === 'last_approval'
        ? t('flow.summary.condApproval', { outcome: t(`approval.state.${step.approvalOutcome ?? 'approved'}`) })
        : t('flow.summary.condRecord', { condition: step.condition ? describe(step.condition) : '–' })
    case 'wait':
      return step.waitKind === 'duration'
        ? t('flow.summary.waitDuration', { minutes: step.durationMinutes ?? 0 })
        : t('flow.summary.waitCondition', { condition: step.condition ? describe(step.condition) : '–' })
  }
}
</script>

<template>
  <p v-if="!steps.length" class="mb-3 text-sm text-muted">{{ t('flow.stepsNone') }}</p>
  <ol v-else class="mb-3 grid gap-2">
    <li v-for="(step, i) in steps" :key="step.id" class="rounded border border-hair p-3">
      <div class="flex flex-wrap items-center gap-2">
        <span class="rounded bg-tag px-2 py-0.5 text-sm font-bold">{{ t(`flow.stepKind.${step.kind}`) }}</span>
        <span class="min-w-0 grow font-bold wrap-anywhere"><bdi>{{ step.name }}</bdi></span>
        <div class="flex items-center gap-1">
          <IconButton icon="edit" :label="t('order.edit', { name: step.name })" @click="emit('edit', path, i)" />
          <IconButton icon="up" :label="t('order.up', { name: step.name })" :disabled="i === 0" @click="emit('move', path, i, i - 1)" />
          <IconButton icon="down" :label="t('order.down', { name: step.name })" :disabled="i === steps.length - 1" @click="emit('move', path, i, i + 1)" />
          <IconButton icon="trash" :label="t('order.remove', { name: step.name })" @click="emit('remove', path, i)" />
        </div>
      </div>
      <p class="mt-1 text-sm text-muted wrap-anywhere"><bdi>{{ summarize(step) }}</bdi></p>

      <div v-if="step.kind === 'condition'" class="mt-3 grid gap-3 border-s-2 border-rule ps-3">
        <div>
          <p class="mb-2 text-sm font-bold">{{ t('flow.branchThen') }}</p>
          <StepList
            :steps="step.thenSteps ?? []"
            :path="[...path, { index: i, branch: 'then' }]"
            :depth="depth + 1"
            :fields="fields"
            :condition-fields="conditionFields"
            :can-add="canAdd && depth < MAX_NEST_DEPTH"
            @edit="(p, at) => emit('edit', p, at)"
            @move="(p, from, to) => emit('move', p, from, to)"
            @remove="(p, at) => emit('remove', p, at)"
          />
        </div>
        <div>
          <p class="mb-2 text-sm font-bold">{{ t('flow.branchElse') }}</p>
          <StepList
            :steps="step.elseSteps ?? []"
            :path="[...path, { index: i, branch: 'else' }]"
            :depth="depth + 1"
            :fields="fields"
            :condition-fields="conditionFields"
            :can-add="canAdd && depth < MAX_NEST_DEPTH"
            @edit="(p, at) => emit('edit', p, at)"
            @move="(p, from, to) => emit('move', p, from, to)"
            @remove="(p, at) => emit('remove', p, at)"
          />
        </div>
      </div>
    </li>
  </ol>
  <AppButton v-if="canAdd" @click="emit('edit', path, steps.length)">{{ t('flow.stepAdd') }}</AppButton>
</template>
