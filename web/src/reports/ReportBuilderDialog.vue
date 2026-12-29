<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getForm, type Field } from '../records/api'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import {
  createReport, runAdHocReport, updateReport,
  type AggregateKind, type AggregateResult, type BucketKind, type ChartType, type Report, type SortKind,
} from './api'
import ReportChart from './ReportChart.vue'

const props = defineProps<{
  tables: { name: string; label: string }[]
  report?: Report
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [report: Report] }>()

const { t } = useI18n()
const session = useSessionStore()
const isAdmin = computed(() => !!session.user?.administrator)

const name = ref('')
const description = ref('')
const table = ref('')
const chartType = ref<string>('bar')
const aggregate = ref<string>('count')
const groupBy = ref('')
const bucket = ref<string>('value')
const metricField = ref('')
const targetQuery = ref('')
const query = ref('')
const sort = ref<string>('value_desc')
const limit = ref('25')
const shared = ref(false)

const fields = ref<Field[]>([])
const loadingFields = ref(false)
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)
const previewing = ref(false)
const previewResult = ref<AggregateResult>()
const previewError = ref('')
const initialSnapshot = ref('')

function snapshot() {
  return JSON.stringify({
    name: name.value, description: description.value, table: table.value,
    chartType: chartType.value, aggregate: aggregate.value, groupBy: groupBy.value,
    bucket: bucket.value, metricField: metricField.value, targetQuery: targetQuery.value,
    query: query.value, sort: sort.value, limit: limit.value, shared: shared.value,
  })
}
const dirty = computed(() => open.value && initialSnapshot.value !== '' && snapshot() !== initialSnapshot.value)

async function loadFields(tableName: string) {
  if (!tableName) {
    fields.value = []
    return
  }
  loadingFields.value = true
  const { data } = await getForm(tableName)
  if (table.value !== tableName) return
  loadingFields.value = false
  fields.value = data?.fields ?? []
}

/** Counts previews, so that only the last one is shown. */
let asked = 0

watch(open, async (isOpen) => {
  asked++
  previewing.value = false
  if (!isOpen) {
    initialSnapshot.value = ''
    return
  }
  errors.value = {}
  failure.value = ''
  previewResult.value = undefined
  previewError.value = ''
  const r = props.report
  if (r) {
    name.value = r.name
    description.value = r.description ?? ''
    table.value = r.table
    chartType.value = r.chartType
    aggregate.value = r.aggregate
    groupBy.value = r.groupBy ?? ''
    bucket.value = r.bucket ?? 'value'
    metricField.value = r.metricField ?? ''
    targetQuery.value = r.targetQuery ?? ''
    query.value = r.query ?? ''
    sort.value = r.sort ?? 'value_desc'
    limit.value = String(r.limit ?? 25)
    shared.value = !!r.shared
  } else {
    name.value = ''
    description.value = ''
    table.value = props.tables.find((item) => item.name === 'task')?.name ?? props.tables[0]?.name ?? ''
    chartType.value = 'bar'
    aggregate.value = 'count'
    groupBy.value = ''
    bucket.value = 'value'
    metricField.value = ''
    targetQuery.value = ''
    query.value = ''
    sort.value = 'value_desc'
    limit.value = '25'
    shared.value = false
  }
  initialSnapshot.value = snapshot()
  await loadFields(table.value)
})

// Only a person's choice clears what depended on the last one. Opening doesn't.
function chooseTable(next: string) {
  if (next === table.value) return
  table.value = next
  chooseGroup('')
  metricField.value = ''
  void loadFields(next)
}

// A preview is only of what is chosen right now.
watch([table, aggregate, groupBy, bucket, metricField, targetQuery, query, sort, limit], () => {
  asked++
  previewing.value = false
  previewResult.value = undefined
}, { flush: 'sync' })

function chooseGroup(next: string) {
  groupBy.value = next
  if (!isDateGroup.value) bucket.value = 'value'
}

const standardGroupFields = computed(() => [
  { name: 'sys_created_on', label: t('reports.field.createdOn'), type: 'date_time' as const },
  { name: 'sys_updated_on', label: t('reports.field.updatedOn'), type: 'date_time' as const },
  { name: 'sys_class_name', label: t('reports.field.tableClass'), type: 'text' as const },
])

const allGroupableFields = computed(() => [
  ...fields.value.filter((f) => f.type !== 'journal').map((f) => ({ name: f.name, label: f.label, type: f.type })),
  ...standardGroupFields.value,
])

const selectedGroupField = computed(() => allGroupableFields.value.find((f) => f.name === groupBy.value))
const isDateGroup = computed(() => selectedGroupField.value?.type === 'date' || selectedGroupField.value?.type === 'date_time')

const tableOptions = computed(() => props.tables.map((item) => ({ value: item.name, label: `${item.label} (${item.name})` })))
const chartTypeOptions = computed(() => [
  { value: 'number', label: t('reports.chart.number') },
  { value: 'bar', label: t('reports.chart.bar') },
  { value: 'line', label: t('reports.chart.line') },
  { value: 'donut', label: t('reports.chart.donut') },
  { value: 'table', label: t('reports.chart.table') },
])
const aggregateOptions = computed(() => [
  { value: 'count', label: t('reports.aggregate.count') },
  { value: 'percent', label: t('reports.aggregate.percent') },
  { value: 'sum', label: t('reports.aggregate.sum') },
  { value: 'avg', label: t('reports.aggregate.avg') },
  { value: 'min', label: t('reports.aggregate.min') },
  { value: 'max', label: t('reports.aggregate.max') },
])
const groupOptions = computed(() => [
  { value: '', label: t('reports.noGrouping') },
  ...allGroupableFields.value.map((f) => ({ value: f.name, label: `${f.label} (${f.name})` })),
])
const bucketOptions = computed(() => {
  const opts = [{ value: 'value', label: t('reports.bucket.value') }]
  if (isDateGroup.value) {
    opts.push(
      { value: 'age', label: t('reports.bucket.age') },
      { value: 'day', label: t('reports.bucket.day') },
      { value: 'week', label: t('reports.bucket.week') },
      { value: 'month', label: t('reports.bucket.month') },
    )
  }
  return opts
})
const numericFieldOptions = computed(() => [
  { value: '', label: t('reports.chooseField') },
  ...fields.value.filter((f) => f.type === 'number').map((f) => ({ value: f.name, label: `${f.label} (${f.name})` })),
  { value: 'sys_mod_count', label: `${t('reports.field.updates')} (sys_mod_count)` },
])
const sortOptions = computed(() => [
  { value: 'value_desc', label: t('reports.sort.valueDesc') },
  { value: 'value_asc', label: t('reports.sort.valueAsc') },
  { value: 'label_asc', label: t('reports.sort.labelAsc') },
  { value: 'label_desc', label: t('reports.sort.labelDesc') },
])

const needsMetric = computed(() => ['sum', 'avg', 'min', 'max'].includes(aggregate.value))

function buildPayload(): Report {
  const parsedLimit = Number.parseInt(limit.value, 10)
  return {
    name: name.value.trim(),
    description: description.value.trim(),
    table: table.value,
    chartType: chartType.value as ChartType,
    aggregate: aggregate.value as AggregateKind,
    groupBy: groupBy.value,
    bucket: (groupBy.value ? bucket.value : 'value') as BucketKind,
    metricField: needsMetric.value ? metricField.value : '',
    targetQuery: aggregate.value === 'percent' ? targetQuery.value.trim() : '',
    query: query.value.trim(),
    sort: sort.value as SortKind,
    limit: Number.isFinite(parsedLimit) ? parsedLimit : 25,
    shared: isAdmin.value ? shared.value : false,
  }
}

async function preview() {
  if (previewing.value || !table.value) return
  previewError.value = ''
  errors.value = {}
  previewing.value = true
  const payload = buildPayload()
  const mine = ++asked
  const { data, error } = await runAdHocReport(payload)
  if (mine !== asked) return
  previewing.value = false
  if (data) {
    previewResult.value = data
  } else {
    previewResult.value = undefined
    errors.value = error?.fields ?? {}
    previewError.value = error?.message ?? t('error.connection')
  }
}

async function save() {
  if (busy.value) return
  errors.value = {}
  failure.value = ''
  busy.value = true
  const payload = buildPayload()
  const reply = props.report?.id
    ? await updateReport(props.report.id, payload)
    : await createReport(payload)
  busy.value = false
  if (reply.data) {
    initialSnapshot.value = snapshot()
    open.value = false
    emit('saved', reply.data)
  } else {
    errors.value = reply.error?.fields ?? {}
    failure.value = reply.error?.message ?? t('error.connection')
  }
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="report?.id ? t('reports.editReport') : t('reports.newReport')">
    <form id="report-builder-form" class="grid gap-1" @submit.prevent="save">
      <FormRow>
        <FormField :label="t('reports.name')" :error="errors.name">
          <TextInput v-model="name" required maxlength="100" />
        </FormField>
        <FormField :label="t('reports.table')" :error="errors.table">
          <SelectInput :model-value="table" :options="tableOptions" @update:model-value="chooseTable" />
        </FormField>
      </FormRow>

      <FormField :label="t('reports.description')" :error="errors.description">
        <TextInput v-model="description" maxlength="300" />
      </FormField>

      <FormRow>
        <FormField :label="t('reports.chartType')" :error="errors.chartType">
          <SelectInput v-model="chartType" :options="chartTypeOptions" />
        </FormField>
        <FormField :label="t('reports.calculation')" :error="errors.aggregate">
          <SelectInput v-model="aggregate" :options="aggregateOptions" />
        </FormField>
      </FormRow>

      <FormRow v-if="needsMetric">
        <FormField :label="t('reports.metricField')" :error="errors.metricField">
          <SelectInput v-model="metricField" :options="numericFieldOptions" />
        </FormField>
      </FormRow>

      <FormField v-if="aggregate === 'percent'" :label="t('reports.targetQuery')" :hint="t('reports.targetQueryHint')" :error="errors.targetQuery">
        <TextInput v-model="targetQuery" placeholder="has_breached=false" />
      </FormField>

      <LoadingSpinner v-if="loadingFields" />
      <FormRow v-else>
        <FormField :label="t('reports.groupBy')" :error="errors.groupBy">
          <SelectInput :model-value="groupBy" :options="groupOptions" @update:model-value="chooseGroup" />
        </FormField>
        <FormField v-if="groupBy" :label="t('reports.bucketLabel')" :error="errors.bucket">
          <SelectInput v-model="bucket" :options="bucketOptions" />
        </FormField>
      </FormRow>

      <FormRow>
        <FormField :label="t('reports.filterQuery')" :hint="t('reports.filterQueryHint')" :error="errors.query">
          <TextInput v-model="query" placeholder="active=true" />
        </FormField>
      </FormRow>

      <FormRow v-if="groupBy">
        <FormField :label="t('reports.sortLabel')" :error="errors.sort">
          <SelectInput v-model="sort" :options="sortOptions" />
        </FormField>
        <FormField :label="t('reports.limitLabel')" :error="errors.limit">
          <TextInput v-model="limit" type="number" min="1" max="100" />
        </FormField>
      </FormRow>

      <div v-if="isAdmin" class="pb-3">
        <CheckBox v-model="shared" :label="t('reports.shared')" />
      </div>

      <FormRow>
        <FormActions>
          <AppButton :disabled="previewing || !table" @click="preview">
            {{ previewing ? t('reports.running') : t('reports.preview') }}
          </AppButton>
        </FormActions>
      </FormRow>

      <div role="alert">
        <p v-if="previewError" class="mb-2 font-bold text-accent">{{ previewError }}</p>
        <p v-if="failure" class="mb-2 font-bold text-accent">{{ failure }}</p>
      </div>

      <section v-if="previewResult" class="mt-2 rounded border border-hair p-4">
        <h3 class="mb-2 text-sm font-bold text-muted uppercase">{{ t('reports.previewTitle') }}</h3>
        <ReportChart :result="previewResult" :chart-type="chartType as ChartType" :title="name || previewResult.tableLabel" />
      </section>
    </form>

    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="report-builder-form" variant="primary" :aria-busy="busy">
        {{ t(busy ? 'state.saving' : 'action.save') }}
      </AppButton>
    </template>
  </AppDialog>
</template>
