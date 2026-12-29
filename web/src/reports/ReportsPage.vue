<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getTables } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import SelectInput from '../ui/SelectInput.vue'
import TabList from '../ui/TabList.vue'
import TabPanel from '../ui/TabPanel.vue'
import { useTabs } from '../ui/tabs'
import {
  deleteDashboard, deleteReport, listDashboards, listReports, runDashboard, savedReportCsvUrl,
  type Dashboard, type DashboardRunResult, type Report,
} from './api'
import DashboardDialog from './DashboardDialog.vue'
import ReportBuilderDialog from './ReportBuilderDialog.vue'
import ReportChart from './ReportChart.vue'
import ReportViewerDialog from './ReportViewerDialog.vue'

const { t } = useI18n()
const selectedTab = ref('dashboard')
useTabs(() => [
  { key: 'dashboard', label: t('reports.tab.dashboard') },
  { key: 'saved', label: t('reports.tab.saved') },
], selectedTab)

const tables = ref<{ name: string; label: string }[]>([])
const reports = ref<Report[]>([])
const dashboards = ref<Dashboard[]>([])
const activeDashboardId = ref('')
const dashboardRun = ref<DashboardRunResult>()
const tableFilter = ref('')

const loading = ref(true)
const runningDashboard = ref(false)
const problem = ref('')
const dashboardProblem = ref('')

// Dialog states
const builderOpen = ref(false)
const editingReport = ref<Report>()
const viewerOpen = ref(false)
const viewingReportId = ref<string>()
const dashboardDialogOpen = ref(false)
const editingDashboard = ref<Dashboard>()
const deletingReport = ref<Report>()
const deletingDashboard = ref<Dashboard>()
const deleteBusy = ref(false)
const deleteError = ref('')

const deleteReportOpen = computed({
  get: () => !!deletingReport.value,
  set: (is) => { if (!is) deletingReport.value = undefined },
})
const deleteDashboardOpen = computed({
  get: () => !!deletingDashboard.value,
  set: (is) => { if (!is) deletingDashboard.value = undefined },
})

const activeDashboard = computed(() => dashboards.value.find((d) => d.id === activeDashboardId.value))
const dashboardOptions = computed(() => dashboards.value.map((d) => ({
  value: d.id!,
  label: d.shared ? d.name : `${d.name} (${t('reports.personal')})`,
})))

const filterTableOptions = computed(() => [
  { value: '', label: t('reports.allTables') },
  ...tables.value.map((item) => ({ value: item.name, label: item.label })),
])

const filteredReports = computed(() =>
  tableFilter.value ? reports.value.filter((r) => r.table === tableFilter.value) : reports.value,
)

async function loadAll(preferredDashId?: string) {
  loading.value = true
  problem.value = ''
  const [tb, rp, db] = await Promise.all([getTables(), listReports(), listDashboards()])
  loading.value = false
  if (!rp.data || !db.data) {
    problem.value = rp.error?.message ?? db.error?.message ?? t('error.text')
    return
  }
  tables.value = tb.data?.tables ?? []
  reports.value = rp.data.reports
  dashboards.value = db.data.dashboards

  const targetId = preferredDashId
    ?? (dashboards.value.some((d) => d.id === activeDashboardId.value) ? activeDashboardId.value : '')
    ?? ''
  const nextId = targetId || dashboards.value[0]?.id || ''
  const changed = nextId !== activeDashboardId.value
  activeDashboardId.value = nextId
  if (!changed && nextId) {
    await loadDashboardRun(nextId)
  } else if (!nextId) {
    dashboardRun.value = undefined
  }
}

async function loadDashboardRun(id: string) {
  if (!id) {
    dashboardRun.value = undefined
    return
  }
  runningDashboard.value = true
  dashboardProblem.value = ''
  const { data, error } = await runDashboard(id)
  if (activeDashboardId.value !== id) return
  runningDashboard.value = false
  if (data) {
    dashboardRun.value = data
  } else {
    dashboardRun.value = undefined
    dashboardProblem.value = error?.message ?? t('error.text')
  }
}

watch(activeDashboardId, (id) => {
  dashboardRun.value = undefined
  if (id) void loadDashboardRun(id)
})

onMounted(() => void loadAll())

function openNewReport() {
  editingReport.value = undefined
  builderOpen.value = true
}

function openEditReport(rep: Report) {
  editingReport.value = rep
  builderOpen.value = true
}

function openViewReport(rep: Report) {
  if (!rep.id) return
  viewingReportId.value = rep.id
  viewerOpen.value = true
}

function openNewDashboard() {
  editingDashboard.value = undefined
  dashboardDialogOpen.value = true
}

function openEditDashboard() {
  if (!activeDashboard.value) return
  editingDashboard.value = activeDashboard.value
  dashboardDialogOpen.value = true
}

function askDeleteReport(rep: Report) {
  deleteError.value = ''
  deletingReport.value = rep
}

function askDeleteDashboard() {
  if (!activeDashboard.value) return
  deleteError.value = ''
  deletingDashboard.value = activeDashboard.value
}

async function confirmDeleteReport() {
  if (deleteBusy.value || !deletingReport.value?.id) return
  deleteBusy.value = true
  deleteError.value = ''
  const { ok, error } = await deleteReport(deletingReport.value.id)
  deleteBusy.value = false
  if (!ok) {
    deleteError.value = error?.message ?? t('error.connection')
    return
  }
  deletingReport.value = undefined
  await loadAll()
}

async function confirmDeleteDashboard() {
  if (deleteBusy.value || !deletingDashboard.value?.id) return
  deleteBusy.value = true
  deleteError.value = ''
  const { ok, error } = await deleteDashboard(deletingDashboard.value.id)
  deleteBusy.value = false
  if (!ok) {
    deleteError.value = error?.message ?? t('error.connection')
    return
  }
  deletingDashboard.value = undefined
  activeDashboardId.value = ''
  await loadAll()
}

async function onReportSaved() {
  await loadAll()
}

async function onDashboardSaved(saved: Dashboard) {
  await loadAll(saved.id)
}

const chartLabels: Record<Report['chartType'], string> = {
  number: 'reports.chart.number',
  bar: 'reports.chart.bar',
  line: 'reports.chart.line',
  donut: 'reports.chart.donut',
  table: 'reports.chart.table',
}
</script>

<template>
  <PageHeader :title="t('reports.title')">
    <AppButton variant="primary" :disabled="!tables.length" @click="openNewReport">{{ t('reports.newReport') }}</AppButton>
  </PageHeader>

  <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
    <AppButton @click="loadAll()">{{ t('error.retry') }}</AppButton>
  </EmptyState>
  <LoadingSpinner v-else-if="loading" />
  <template v-else>
    <TabList :label="t('reports.title')" class="mb-6" />

    <TabPanel tab="dashboard">
      <FormRow class="mb-4">
        <FormField v-if="dashboards.length" :label="t('reports.dashboardLabel')">
          <SelectInput v-model="activeDashboardId" :options="dashboardOptions" />
        </FormField>
        <FormActions>
          <AppButton v-if="activeDashboardId" :disabled="runningDashboard" @click="loadDashboardRun(activeDashboardId)">
            {{ t('reports.refresh') }}
          </AppButton>
          <AppButton @click="openNewDashboard">{{ t('reports.newDashboard') }}</AppButton>
          <AppButton v-if="activeDashboard?.canEdit" @click="openEditDashboard">{{ t('action.edit') }}</AppButton>
          <AppButton v-if="activeDashboard?.canEdit" variant="danger" @click="askDeleteDashboard">{{ t('action.delete') }}</AppButton>
        </FormActions>
      </FormRow>

      <EmptyState v-if="!dashboards.length" :title="t('reports.noDashboards')" :text="t('reports.noDashboardsText')">
        <AppButton variant="primary" @click="openNewDashboard">{{ t('reports.newDashboard') }}</AppButton>
      </EmptyState>
      <EmptyState v-else-if="dashboardProblem" :title="t('error.title')" :text="dashboardProblem">
        <AppButton @click="loadDashboardRun(activeDashboardId)">{{ t('error.retry') }}</AppButton>
      </EmptyState>
      <LoadingSpinner v-else-if="runningDashboard && !dashboardRun" />
      <template v-else-if="dashboardRun">
        <p v-if="dashboardRun.dashboard.description" class="mb-4 text-sm text-muted">
          <bdi>{{ dashboardRun.dashboard.description }}</bdi>
        </p>
        <EmptyState v-if="!dashboardRun.widgets.length" :title="t('reports.noWidgets')" :text="t('reports.noWidgetsText')" quiet />
        <div v-else :aria-busy="runningDashboard" class="grid gap-4 lg:grid-cols-2">
          <article
            v-for="item in dashboardRun.widgets"
            :key="item.widget.id ?? item.widget.reportId"
            :class="{ 'lg:col-span-2': item.widget.width === 2 }"
            class="flex min-w-0 flex-col gap-3 rounded border border-hair bg-bg p-4"
          >
            <header class="flex flex-wrap items-start justify-between gap-2 border-b border-hair pb-2">
              <div class="min-w-0 grow">
                <h2 class="text-base tracking-normal normal-case wrap-anywhere">
                  <bdi>{{ item.widget.title || item.report?.name || t('reports.unavailable') }}</bdi>
                </h2>
                <p v-if="item.report?.tableLabel" class="text-xs text-muted">
                  <bdi>{{ item.report.tableLabel }}</bdi>
                </p>
              </div>
              <div v-if="item.report?.id" class="flex shrink-0 items-center gap-3">
                <button
                  type="button"
                  class="inline-flex min-h-8 cursor-pointer items-center text-sm font-bold text-accent underline hover:text-accent-hover"
                  @click="openViewReport(item.report)"
                >
                  {{ t('reports.open') }}
                </button>
                <a
                  :href="savedReportCsvUrl(item.report.id)"
                  class="inline-flex min-h-8 items-center text-sm font-bold text-accent underline hover:text-accent-hover"
                >
                  {{ t('reports.csvShort') }}
                </a>
              </div>
            </header>

            <p v-if="!item.report" class="py-4 text-sm text-muted">{{ t('reports.widgetForbidden') }}</p>
            <p v-else-if="item.error" role="alert" class="py-4 text-sm font-bold text-accent">{{ item.error }}</p>
            <ReportChart
              v-else-if="item.result"
              :result="item.result"
              :chart-type="item.report.chartType"
              :title="item.widget.title || item.report.name"
            />
          </article>
        </div>
      </template>
    </TabPanel>

    <TabPanel tab="saved">
      <FormRow class="mb-4">
        <FormField :label="t('reports.filterByTable')">
          <SelectInput v-model="tableFilter" :options="filterTableOptions" />
        </FormField>
      </FormRow>

      <EmptyState v-if="!filteredReports.length" :title="t('reports.noReports')" :text="t('reports.noReportsText')" quiet />
      <div v-else role="region" :aria-label="t('reports.tab.saved')" tabindex="0" class="overflow-x-auto rounded border border-hair">
        <table class="w-full border-collapse text-start">
          <thead>
            <tr class="border-b border-rule bg-tag">
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('reports.name') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('reports.table') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('reports.chartType') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('reports.scope') }}</th>
              <th scope="col" class="h-11 px-3 text-end whitespace-nowrap">{{ t('reports.actions') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="rep in filteredReports" :key="rep.id" class="border-b border-hair last:border-0 hover:bg-tag">
              <td class="px-3 py-1">
                <button
                  type="button"
                  class="min-h-9 cursor-pointer text-start font-bold text-accent underline hover:text-accent-hover wrap-anywhere"
                  @click="openViewReport(rep)"
                >
                  <bdi>{{ rep.name }}</bdi>
                </button>
              </td>
              <td class="px-3 py-1 whitespace-nowrap"><bdi>{{ rep.tableLabel || rep.table }}</bdi></td>
              <td class="px-3 py-1 whitespace-nowrap">{{ t(chartLabels[rep.chartType]) }}</td>
              <td class="px-3 py-1 whitespace-nowrap">
                <span class="inline-block rounded px-2 py-0.5 text-sm font-bold" :class="rep.shared ? 'bg-selected text-selected-ink' : 'bg-tag text-muted'">
                  {{ t(rep.shared ? 'reports.scopeShared' : 'reports.personal') }}
                </span>
              </td>
              <td class="px-3 py-1 text-end whitespace-nowrap">
                <div class="inline-flex items-center gap-3">
                  <a
                    v-if="rep.id"
                    :href="savedReportCsvUrl(rep.id)"
                    class="inline-flex min-h-9 items-center font-bold text-accent underline hover:text-accent-hover"
                  >
                    {{ t('reports.csvShort') }}
                  </a>
                  <button
                    v-if="rep.canEdit"
                    type="button"
                    class="inline-flex min-h-9 cursor-pointer items-center font-bold text-accent underline hover:text-accent-hover"
                    @click="openEditReport(rep)"
                  >
                    {{ t('action.edit') }}
                  </button>
                  <button
                    v-if="rep.canEdit"
                    type="button"
                    class="inline-flex min-h-9 cursor-pointer items-center font-bold text-accent underline hover:text-accent-hover"
                    @click="askDeleteReport(rep)"
                  >
                    {{ t('action.delete') }}
                  </button>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </TabPanel>
  </template>

  <ReportBuilderDialog v-model:open="builderOpen" :tables="tables" :report="editingReport" @saved="onReportSaved" />
  <ReportViewerDialog v-model:open="viewerOpen" :report-id="viewingReportId" @edit="(r) => { viewerOpen = false; openEditReport(r) }" />
  <DashboardDialog v-model:open="dashboardDialogOpen" :dashboard="editingDashboard" :reports="reports" @saved="onDashboardSaved" />

  <AppDialog v-model:open="deleteReportOpen" :busy="deleteBusy" :title="t('reports.deleteReportTitle')">
    <p>{{ t('reports.deleteReportConfirm', { name: deletingReport?.name ?? '' }) }}</p>
    <div role="alert"><p v-if="deleteError" class="mt-2 font-bold text-accent">{{ deleteError }}</p></div>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="danger" :aria-busy="deleteBusy" @click="confirmDeleteReport">{{ t('action.delete') }}</AppButton>
    </template>
  </AppDialog>

  <AppDialog v-model:open="deleteDashboardOpen" :busy="deleteBusy" :title="t('reports.deleteDashboardTitle')">
    <p>{{ t('reports.deleteDashboardConfirm', { name: deletingDashboard?.name ?? '' }) }}</p>
    <div role="alert"><p v-if="deleteError" class="mt-2 font-bold text-accent">{{ deleteError }}</p></div>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="danger" :aria-busy="deleteBusy" @click="confirmDeleteDashboard">{{ t('action.delete') }}</AppButton>
    </template>
  </AppDialog>
</template>
