<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import IconButton from '../ui/IconButton.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import { createDashboard, updateDashboard, type Dashboard, type DashboardWidget, type Report } from './api'

const props = defineProps<{
  dashboard?: Dashboard
  reports: Report[]
}>()

const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [dashboard: Dashboard] }>()

const { t } = useI18n()
const session = useSessionStore()
const isAdmin = computed(() => !!session.user?.administrator)

const name = ref('')
const description = ref('')
const isDefault = ref(false)
const shared = ref(false)
const widgets = ref<{ reportId: string; title: string; width: string }[]>([])
const addReportId = ref('')
const errors = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)
const initialSnapshot = ref('')

const availableReports = computed(() =>
  props.reports.filter((r) => !shared.value || r.shared),
)

const reportOptions = computed(() => [
  { value: '', label: t('reports.chooseReport') },
  ...availableReports.value.map((r) => ({ value: r.id!, label: `${r.name} (${r.tableLabel ?? r.table})` })),
])

const widthOptions = computed(() => [
  { value: '1', label: t('reports.widthHalf') },
  { value: '2', label: t('reports.widthFull') },
])

function snapshot() {
  return JSON.stringify({
    name: name.value,
    description: description.value,
    isDefault: isDefault.value,
    shared: shared.value,
    widgets: widgets.value,
  })
}
const dirty = computed(() => open.value && initialSnapshot.value !== '' && snapshot() !== initialSnapshot.value)

watch(open, (isOpen) => {
  if (!isOpen) {
    initialSnapshot.value = ''
    return
  }
  errors.value = {}
  failure.value = ''
  addReportId.value = ''
  const d = props.dashboard
  if (d) {
    name.value = d.name
    description.value = d.description ?? ''
    isDefault.value = d.isDefault
    shared.value = d.shared
    widgets.value = d.widgets.map((w) => ({
      reportId: w.reportId,
      title: w.title ?? '',
      width: w.width === 2 ? '2' : '1',
    }))
  } else {
    name.value = ''
    description.value = ''
    isDefault.value = false
    shared.value = false
    widgets.value = []
  }
  initialSnapshot.value = snapshot()
})

function addWidget() {
  if (!addReportId.value) return
  widgets.value.push({ reportId: addReportId.value, title: '', width: '1' })
  addReportId.value = ''
}

function removeWidget(index: number) {
  widgets.value.splice(index, 1)
}

function moveWidget(index: number, delta: -1 | 1) {
  const next = index + delta
  if (next < 0 || next >= widgets.value.length) return
  const [item] = widgets.value.splice(index, 1)
  widgets.value.splice(next, 0, item!)
}

function reportName(id: string): string {
  return props.reports.find((r) => r.id === id)?.name ?? t('reports.unavailable')
}

async function save() {
  if (busy.value) return
  errors.value = {}
  failure.value = ''
  busy.value = true
  const payload: Dashboard = {
    name: name.value.trim(),
    description: description.value.trim(),
    isDefault: isDefault.value,
    shared: isAdmin.value ? shared.value : false,
    widgets: widgets.value.map((w, i): DashboardWidget => ({
      reportId: w.reportId,
      title: w.title.trim(),
      width: w.width === '2' ? 2 : 1,
      position: i + 1,
    })),
  }
  const reply = props.dashboard?.id
    ? await updateDashboard(props.dashboard.id, payload)
    : await createDashboard(payload)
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
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="dashboard?.id ? t('reports.editDashboard') : t('reports.newDashboard')">
    <form id="dashboard-editor-form" class="grid gap-2" @submit.prevent="save">
      <FormField :label="t('reports.name')" :error="errors.name">
        <TextInput v-model="name" required maxlength="100" />
      </FormField>

      <FormField :label="t('reports.description')" :error="errors.description">
        <TextInput v-model="description" maxlength="300" />
      </FormField>

      <div class="flex flex-wrap gap-6 pb-2">
        <CheckBox v-model="isDefault" :label="t('reports.defaultDashboard')" />
        <CheckBox v-if="isAdmin" v-model="shared" :label="t('reports.shared')" />
      </div>

      <fieldset class="grid gap-3 rounded border border-hair p-3">
        <legend class="px-1 font-bold">{{ t('reports.widgets') }}</legend>
        <p v-if="errors.widgets" role="alert" class="text-sm font-bold text-accent">{{ errors.widgets }}</p>

        <FormRow>
          <FormField :label="t('reports.addWidget')">
            <SelectInput v-model="addReportId" :options="reportOptions" />
          </FormField>
          <FormActions>
            <AppButton :disabled="!addReportId" @click="addWidget">{{ t('reports.add') }}</AppButton>
          </FormActions>
        </FormRow>

        <p v-if="!widgets.length" class="text-sm text-muted">{{ t('reports.noWidgets') }}</p>
        <ul v-else class="grid gap-3">
          <li v-for="(w, idx) in widgets" :key="`${w.reportId}-${idx}`" class="grid gap-2 rounded border border-hair bg-tag p-3">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <span class="font-bold wrap-anywhere"><bdi>{{ reportName(w.reportId) }}</bdi></span>
              <div class="flex items-center gap-1">
                <IconButton icon="up" :label="t('reports.moveUp')" :disabled="idx === 0" @click="moveWidget(idx, -1)" />
                <IconButton icon="down" :label="t('reports.moveDown')" :disabled="idx === widgets.length - 1" @click="moveWidget(idx, 1)" />
                <IconButton icon="trash" :label="t('reports.removeWidget')" @click="removeWidget(idx)" />
              </div>
            </div>
            <p v-if="errors[`widgets.${idx}.reportId`]" role="alert" class="text-sm font-bold text-accent">
              {{ errors[`widgets.${idx}.reportId`] }}
            </p>
            <FormRow>
              <FormField :label="t('reports.widgetTitle')" :error="errors[`widgets.${idx}.title`]">
                <TextInput v-model="w.title" :placeholder="reportName(w.reportId)" maxlength="100" />
              </FormField>
              <FormField :label="t('reports.widgetWidth')" :error="errors[`widgets.${idx}.width`]">
                <SelectInput v-model="w.width" :options="widthOptions" />
              </FormField>
            </FormRow>
          </li>
        </ul>
      </fieldset>

      <div role="alert">
        <p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p>
      </div>
    </form>

    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="dashboard-editor-form" variant="primary" :aria-busy="busy">
        {{ t(busy ? 'state.saving' : 'action.save') }}
      </AppButton>
    </template>
  </AppDialog>
</template>
