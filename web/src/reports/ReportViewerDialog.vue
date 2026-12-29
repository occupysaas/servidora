<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { runSavedReport, savedReportCsvUrl, type AggregateResult, type Report } from './api'
import { formatMetric, recordsLink } from './format'
import ReportChart from './ReportChart.vue'

const props = defineProps<{ reportId?: string }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ edit: [report: Report] }>()

const { t, locale } = useI18n()
const loading = ref(false)
const failure = ref('')
const report = ref<Report>()
const result = ref<AggregateResult>()

/** Counts requests, so that a slow one doesn't replace a later one. */
let asked = 0

async function load() {
  if (!props.reportId) return
  const mine = ++asked
  loading.value = true
  failure.value = ''
  const { data, error } = await runSavedReport(props.reportId)
  if (mine !== asked) return
  loading.value = false
  if (data) {
    report.value = data.report
    result.value = data.result
  } else {
    report.value = undefined
    result.value = undefined
    failure.value = error?.message ?? t('error.text')
  }
}

watch([open, () => props.reportId], ([isOpen, id]) => {
  if (isOpen && id) void load()
})

const title = computed(() => report.value?.name ?? t('reports.viewReport'))
</script>

<template>
  <AppDialog v-model:open="open" large :title="title">
    <LoadingSpinner v-if="loading" />
    <EmptyState v-else-if="failure" :title="t('error.title')" :text="failure">
      <AppButton @click="load">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <div v-else-if="report && result" class="grid gap-6">
      <div class="flex flex-wrap items-center gap-2">
        <AppButton :to="recordsLink(result.table, result.baseQuery)">{{ t('reports.viewRecords') }}</AppButton>
        <AppButton v-if="report.id" :href="savedReportCsvUrl(report.id)">{{ t('reports.exportCsv') }}</AppButton>
        <AppButton v-if="report.canEdit" @click="emit('edit', report)">{{ t('action.edit') }}</AppButton>
        <AppButton @click="load">{{ t('reports.refresh') }}</AppButton>
      </div>

      <p v-if="report.description" class="text-sm text-muted"><bdi>{{ report.description }}</bdi></p>

      <dl class="grid gap-4 rounded border border-hair bg-tag p-4 sm:grid-cols-3">
        <div>
          <dt class="text-sm text-muted">{{ t('reports.table') }}</dt>
          <dd class="font-bold"><bdi>{{ result.tableLabel }}</bdi></dd>
        </div>
        <div>
          <dt class="text-sm text-muted">{{ t('reports.records') }}</dt>
          <dd class="font-bold tabular-nums">{{ result.totalRecords }}</dd>
        </div>
        <div>
          <dt class="text-sm text-muted">{{ t('reports.summaryValue') }}</dt>
          <dd class="font-bold tabular-nums">{{ formatMetric(result.summaryValue, result.aggregate, locale) }}</dd>
        </div>
      </dl>

      <section class="rounded border border-hair p-4">
        <ReportChart :result="result" :chart-type="report.chartType" :title="report.name" />
      </section>

      <section v-if="result.groupBy && report.chartType !== 'table' && result.rows.length" class="grid gap-2">
        <h3 class="text-sm font-bold text-muted uppercase">{{ t('reports.breakdown') }}</h3>
        <ReportChart :result="result" chart-type="table" :title="report.name" />
      </section>

      <p v-if="result.truncated" class="text-sm text-muted">
        {{ t('reports.truncatedNotice', { shown: result.rows.length, total: result.totalGroups }) }}
      </p>
    </div>
  </AppDialog>
</template>
