<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { listTaskTargets, type Progress, type TaskTarget } from './api'
import { clampPercent, formatDuration } from './format'

// Live service level targets attached to one task.
const props = defineProps<{ id: string }>()
const { t } = useI18n()
const { moment } = useFields()
type Target = TaskTarget & Partial<Progress>
const targets = ref<Target[]>()
const problem = ref('')
const loading = ref(false)
let request = 0

async function load() {
  const now = ++request
  loading.value = true
  const { data, error } = await listTaskTargets(props.id)
  if (now !== request) return
  loading.value = false
  problem.value = ''
  if (data) targets.value = data.targets
  else problem.value = error?.message ?? t('error.connection')
}
watch(() => props.id, () => {
  targets.value = undefined
  void load()
}, { immediate: true })

// The clock runs on while this is open.
const timer = setInterval(() => {
  if (!loading.value && !document.hidden && (problem.value || targets.value?.some((item) => item.active))) void load()
}, 15_000)
onBeforeUnmount(() => {
  clearInterval(timer)
  request++
})
/** Whether the person may read how far a target is. */
const known = (item: Target): item is TaskTarget & Progress => item.stage !== undefined

const stageLabels: Record<Progress['stage'], string> = {
  in_progress: 'sla.stage.in_progress',
  paused: 'sla.stage.paused',
  achieved: 'sla.stage.achieved',
  breached: 'sla.stage.breached',
  cancelled: 'sla.stage.cancelled',
}
const typeLabels: Record<NonNullable<TaskTarget['targetType']>, string> = {
  response: 'sla.type.response',
  resolution: 'sla.type.resolution',
}

const stageBadge = (item: Progress) => {
  if (item.hasBreached || item.stage === 'breached') return 'bg-accent-soft text-accent border border-accent'
  if (item.stage === 'achieved') return 'bg-selected text-selected-ink border border-selected-rule'
  if (item.warningReached && item.active) return 'bg-accent-soft text-accent border border-accent'
  return 'bg-tag text-ink border border-hair'
}

const barColor = (item: Progress) => {
  if (item.hasBreached || item.stage === 'breached' || (item.warningReached && item.active)) return 'bg-accent'
  return 'bg-selected-rule'
}
</script>

<template>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
    <AppButton @click="load">{{ t('error.retry') }}</AppButton>
  </EmptyState>
  <LoadingSpinner v-else-if="loading && !targets" />
  <EmptyState v-else-if="!targets?.length" :title="t('sla.noneTask')" quiet />
  <div v-else class="grid gap-4" :aria-busy="loading">
    <article v-for="item in targets" :key="item.sys_id" class="rounded border border-hair p-4">
      <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
        <div class="min-w-0">
          <h3 class="text-base font-bold wrap-anywhere"><bdi>{{ item.name || t('sla.title') }}</bdi></h3>
          <p class="text-sm text-muted">
            {{ [item.targetType && t(typeLabels[item.targetType]), item.scheduleName ? `${item.scheduleName} (${item.timezone})` : item.timezone && t('sla.aroundClock')].filter(Boolean).join(' · ') }}
          </p>
        </div>
        <div v-if="known(item)" class="flex flex-wrap items-center gap-2">
          <span v-if="item.warningReached && !item.hasBreached && item.active" class="rounded border border-accent bg-accent-soft px-2 py-0.5 text-sm font-bold text-accent">
            {{ t('sla.warning') }}
          </span>
          <span class="rounded px-2 py-0.5 text-sm font-bold" :class="stageBadge(item)">
            {{ t(stageLabels[item.stage]) }}
          </span>
        </div>
      </div>

      <div
        v-if="known(item)"
        role="progressbar"
        :aria-label="item.name || t('sla.title')"
        :aria-valuenow="clampPercent(item.businessPercentage)"
        aria-valuemin="0"
        aria-valuemax="100"
        class="mb-3 h-2.5 w-full overflow-hidden rounded bg-tag"
      >
        <div class="h-full transition-all" :class="barColor(item)" :style="{ width: `${clampPercent(item.businessPercentage)}%` }" />
      </div>

      <dl v-if="known(item)" class="grid gap-x-6 gap-y-2 text-sm sm:grid-cols-2 lg:grid-cols-4">
        <div>
          <dt class="text-muted">{{ t('sla.elapsed') }}</dt>
          <dd class="font-bold">{{ formatDuration(item.businessDurationSeconds) }} / {{ formatDuration(item.targetDurationSeconds) }} ({{ Math.round(item.businessPercentage) }}%)</dd>
        </div>
        <div>
          <dt class="text-muted">{{ t('sla.remaining') }}</dt>
          <dd class="font-bold">{{ item.hasBreached ? t('sla.stage.breached') : formatDuration(item.remainingBusinessSeconds) }}</dd>
        </div>
        <div v-if="item.plannedEndTime">
          <dt class="text-muted">{{ t('sla.plannedEnd') }}</dt>
          <dd><time :datetime="item.plannedEndTime">{{ moment(item.plannedEndTime) }}</time></dd>
        </div>
        <div v-else-if="item.endTime">
          <dt class="text-muted">{{ t('sla.ended') }}</dt>
          <dd><time :datetime="item.endTime">{{ moment(item.endTime) }}</time></dd>
        </div>
        <div v-else-if="item.pauseTime">
          <dt class="text-muted">{{ t('sla.pausedSince') }}</dt>
          <dd><time :datetime="item.pauseTime">{{ moment(item.pauseTime) }}</time></dd>
        </div>
        <div v-if="item.breachedAt">
          <dt class="text-muted">{{ t('sla.breachedAt') }}</dt>
          <dd class="font-bold text-accent"><time :datetime="item.breachedAt">{{ moment(item.breachedAt) }}</time></dd>
        </div>
        <div v-else-if="item.warningTime">
          <dt class="text-muted">{{ t('sla.warningAt') }}</dt>
          <dd><time :datetime="item.warningTime">{{ moment(item.warningTime) }}</time></dd>
        </div>
      </dl>
    </article>
  </div>
</template>
