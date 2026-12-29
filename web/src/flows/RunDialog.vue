<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { cancelFlowRun, getFlowRun, type FlowRun } from './api'

const props = defineProps<{ runId?: string }>()
const emit = defineEmits<{ close: []; changed: [] }>()
const { t, n } = useI18n()
const { moment } = useFields()

const open = computed({ get: () => !!props.runId, set: (is) => { if (!is) emit('close') } })
const run = ref<FlowRun>()
const problem = ref('')
const cancelling = ref(false)
const cancelError = ref('')

let req = 0
async function load() {
  const now = ++req
  run.value = undefined
  problem.value = ''
  cancelError.value = ''
  if (!props.runId) return
  const { data, error } = await getFlowRun(props.runId)
  if (now !== req) return
  if (data) run.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch(() => props.runId, () => void load(), { immediate: true })

async function cancel() {
  if (!run.value || cancelling.value) return
  cancelling.value = true
  cancelError.value = ''
  const { data, error } = await cancelFlowRun(run.value.id)
  cancelling.value = false
  if (data) {
    run.value = data
    emit('changed')
  } else {
    cancelError.value = error?.message ?? t('error.connection')
  }
}

const formatDetail = (detail: Record<string, unknown>) =>
  Object.keys(detail).length ? JSON.stringify(detail) : '–'
</script>

<template>
  <AppDialog v-model:open="open" wide :busy="cancelling" :title="t('flow.runTitle')">
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
      <AppButton @click="load">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="!run" />
    <template v-else>
      <div class="mb-4 flex flex-wrap items-center gap-2">
        <span class="rounded bg-tag px-2 py-1 font-bold">{{ t(`flow.runStatus.${run.status}`) }}</span>
        <AppButton v-if="run.status === 'waiting' || run.status === 'running'" variant="danger" :aria-busy="cancelling" @click="cancel">
          {{ t(cancelling ? 'state.saving' : 'flow.cancelRun') }}
        </AppButton>
      </div>
      <div role="alert"><p v-if="cancelError" class="mb-3 font-bold text-accent">{{ cancelError }}</p></div>

      <dl class="mb-4 grid gap-3 sm:grid-cols-3">
        <div><dt class="text-muted">{{ t('log.table') }}</dt><dd><bdi>{{ run.table }}</bdi></dd></div>
        <div><dt class="text-muted">{{ t('log.record') }}</dt><dd class="wrap-anywhere"><bdi>{{ run.recordId }}</bdi></dd></div>
        <div><dt class="text-muted">{{ t('log.who') }}</dt><dd class="wrap-anywhere"><bdi>{{ run.triggeredBy }}</bdi></dd></div>
        <div><dt class="text-muted">{{ t('flow.startedAt') }}</dt><dd>{{ moment(run.startedAt) }}</dd></div>
        <div v-if="run.finishedAt"><dt class="text-muted">{{ t('flow.finishedAt') }}</dt><dd>{{ moment(run.finishedAt) }}</dd></div>
        <div><dt class="text-muted">{{ t('flow.stepsExecuted') }}</dt><dd>{{ n(run.stepsExecuted) }}</dd></div>
        <div v-if="run.waitingKind" class="sm:col-span-3">
          <dt class="text-muted">{{ t('flow.waitingFor') }}</dt>
          <dd class="wrap-anywhere">
            <bdi>{{ run.waitingKind }}</bdi>
            <template v-if="run.waitingCondition"> – <bdi>{{ run.waitingCondition }}</bdi></template>
            <template v-else-if="run.resumeAt"> – {{ moment(run.resumeAt) }}</template>
            <template v-else-if="run.waitingTaskId"> – <bdi>{{ run.waitingTaskId }}</bdi></template>
          </dd>
        </div>
        <div v-if="run.errorMessage" class="sm:col-span-3">
          <dt class="text-muted">{{ t('flow.errorMessage') }}</dt>
          <dd class="font-bold text-accent wrap-anywhere"><bdi>{{ run.errorMessage }}</bdi></dd>
        </div>
      </dl>

      <h3 class="mb-2 font-bold">{{ t('flow.auditLog') }}</h3>
      <EmptyState v-if="!run.steps.length" :title="t('flow.auditEmpty')" quiet />
      <div v-else role="region" :aria-label="t('flow.auditLog')" tabindex="0" class="overflow-x-auto rounded border border-hair">
        <table class="w-full border-collapse text-start">
          <thead>
            <tr class="border-b border-rule bg-tag">
              <th v-for="col in ['flow.stepName', 'flow.stepType', 'flow.status', 'flow.detail', 'log.when']" :key="col" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(col) }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="entry in run.steps" :key="entry.id" class="border-b border-hair last:border-0 hover:bg-tag">
              <td class="px-3 py-1 wrap-anywhere"><bdi>{{ entry.stepName }}</bdi></td>
              <td class="px-3 py-1 whitespace-nowrap"><bdi>{{ entry.stepKind }}</bdi></td>
              <td class="px-3 py-1 whitespace-nowrap">{{ entry.status }}</td>
              <td class="max-w-72 px-3 py-1 text-sm wrap-anywhere"><code dir="ltr">{{ formatDetail(entry.detail) }}</code></td>
              <td class="px-3 py-1 whitespace-nowrap"><time :datetime="entry.at">{{ moment(entry.at) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </AppDialog>
</template>
