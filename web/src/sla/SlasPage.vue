<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { findTaskTables } from '../admin/api'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TabList from '../ui/TabList.vue'
import TabPanel from '../ui/TabPanel.vue'
import TextInput from '../ui/TextInput.vue'
import { usePaged } from '../ui/paged'
import { useTabs } from '../ui/tabs'
import {
  createDefinition, createSchedule, deleteDefinition, deleteSchedule,
  findSchedules, getSchedule, listDefinitions, listSchedules, updateDefinition, updateSchedule,
  type SlaDefinition, type SlaHoliday, type SlaSchedule, type SlaWindow,
} from './api'
import { formatDuration, formatMinute, parseMinute, splitDuration, units, type Unit } from './format'

const { t, n } = useI18n()
const selectedTab = ref('definitions')
useTabs(() => [
  { key: 'definitions', label: t('sla.tab.definitions') },
  { key: 'schedules', label: t('sla.tab.schedules') },
], selectedTab)

const definitions = usePaged(50, listDefinitions)
const schedules = usePaged(50, listSchedules)

const weekdayOptions = computed(() => [
  { value: '0', label: t('sla.day.0') },
  { value: '1', label: t('sla.day.1') },
  { value: '2', label: t('sla.day.2') },
  { value: '3', label: t('sla.day.3') },
  { value: '4', label: t('sla.day.4') },
  { value: '5', label: t('sla.day.5') },
  { value: '6', label: t('sla.day.6') },
])
const aroundClock = computed(() => ({ value: '', label: t('sla.aroundClock') }))
/** What the fields already have, so that they show its name. */
const tableOptions = computed(() => (defTable.value ? [{ value: defTable.value, label: defTable.value }] : []))
const scheduleOptions = computed(() => {
  const d = editingDef.value
  return d?.scheduleId ? [aroundClock.value, { value: d.scheduleId, label: `${d.scheduleName} (${d.timezone})` }] : [aroundClock.value]
})
const unitLabels: Record<Unit, string> = { seconds: 'sla.unit.seconds', minutes: 'sla.unit.minutes', hours: 'sla.unit.hours', days: 'sla.unit.days' }
const unitOptions = computed(() => (['minutes', 'hours', 'days', 'seconds'] as const).map((value) => ({ value, label: t(unitLabels[value]) })))
const typeLabels: Record<'response' | 'resolution', string> = {
  response: 'sla.type.response',
  resolution: 'sla.type.resolution',
}
const targetTypeOptions = computed(() => [
  { value: 'response', label: t('sla.type.response') },
  { value: 'resolution', label: t('sla.type.resolution') },
])

// Definition modal state
const editingDef = ref<SlaDefinition>()
const defOpen = computed({ get: () => !!editingDef.value, set: (is) => { if (!is) editingDef.value = undefined } })
const defName = ref('')
const defTable = ref('incident')
const defType = ref('resolution')
const defAmount = ref('1')
const defUnit = ref<string>('hours')
const defWarning = ref('75')
const defSchedule = ref('')
const defStart = ref('')
const defPause = ref('')
const defStop = ref('')
const defCancel = ref('')
const defActive = ref(true)
const defNow = computed(() => JSON.stringify([defName.value, defTable.value, defType.value, defAmount.value, defUnit.value, defWarning.value, defSchedule.value, defStart.value, defPause.value, defStop.value, defCancel.value, defActive.value]))
const defBefore = ref('')
const defErrors = ref<Record<string, string>>({})
const defFailure = ref('')
const defBusy = ref(false)

function openDef(existing?: SlaDefinition) {
  defErrors.value = {}
  defFailure.value = ''
  if (existing) {
    editingDef.value = existing
    defName.value = existing.name
    defTable.value = existing.table
    defType.value = existing.targetType
    const { amount, unit } = splitDuration(existing.durationSeconds)
    defAmount.value = String(amount)
    defUnit.value = unit
    defWarning.value = String(existing.warningPercent)
    defSchedule.value = existing.scheduleId ?? ''
    defStart.value = existing.startCondition ?? ''
    defPause.value = existing.pauseCondition ?? ''
    defStop.value = existing.stopCondition ?? ''
    defCancel.value = existing.cancelCondition ?? ''
    defActive.value = existing.active
  } else {
    editingDef.value = { name: '', table: 'incident', targetType: 'resolution', durationSeconds: 3600, warningPercent: 75, active: true, position: 0 }
    defName.value = ''
    defTable.value = 'incident'
    defType.value = 'resolution'
    defAmount.value = '1'
    defUnit.value = 'hours'
    defWarning.value = '75'
    defSchedule.value = ''
    defStart.value = ''
    defPause.value = ''
    defStop.value = ''
    defCancel.value = ''
    defActive.value = true
  }
  defBefore.value = defNow.value
}

async function saveDef() {
  if (defBusy.value || !editingDef.value) return
  defErrors.value = {}
  defFailure.value = ''
  const amount = Number(defAmount.value)
  const warn = Number(defWarning.value)
  if (!Number.isInteger(amount) || amount < 1) {
    defErrors.value.durationSeconds = t('field.whole')
    return
  }
  if (!Number.isInteger(warn) || warn < 0 || warn > 99) {
    defErrors.value.warningPercent = t('field.whole')
    return
  }
  const payload: SlaDefinition = {
    name: defName.value.trim(),
    table: defTable.value,
    targetType: defType.value === 'response' ? 'response' : 'resolution',
    durationSeconds: amount * units[defUnit.value as Unit],
    warningPercent: warn,
    scheduleId: defSchedule.value || undefined,
    startCondition: defStart.value.trim(),
    pauseCondition: defPause.value.trim(),
    stopCondition: defStop.value.trim(),
    cancelCondition: defCancel.value.trim(),
    active: defActive.value,
    position: editingDef.value.position ?? 0,
  }
  defBusy.value = true
  const res = editingDef.value.id ? await updateDefinition(editingDef.value.id, payload) : await createDefinition(payload)
  defBusy.value = false
  if (!res.ok) {
    defErrors.value = res.error?.fields ?? {}
    if (!Object.keys(defErrors.value).length) defFailure.value = res.error?.message ?? t('error.connection')
    return
  }
  editingDef.value = undefined
  await definitions.load()
}

// Schedule modal state
interface WindowDraft { dayOfWeek: string; start: string; end: string }
interface HolidayDraft { date: string; name: string; annual: boolean }
const editingSched = ref<SlaSchedule>()
const schedOpen = computed({ get: () => !!editingSched.value, set: (is) => { if (!is) editingSched.value = undefined } })
const schedName = ref('')
const schedTz = ref('UTC')
const schedWindows = ref<WindowDraft[]>([])
const schedHolidays = ref<HolidayDraft[]>([])
const schedNow = computed(() => JSON.stringify([schedName.value, schedTz.value, schedWindows.value, schedHolidays.value]))
const schedBefore = ref('')
const schedErrors = ref<Record<string, string>>({})
const schedFailure = ref('')
const schedBusy = ref(false)

function openSched(existing?: SlaSchedule) {
  schedErrors.value = {}
  schedFailure.value = ''
  if (existing) {
    editingSched.value = existing
    schedName.value = existing.name
    schedTz.value = existing.timezone
    schedWindows.value = existing.windows.map((w) => ({ dayOfWeek: String(w.dayOfWeek), start: formatMinute(w.startMinute), end: formatMinute(w.endMinute) }))
    schedHolidays.value = existing.holidays.map((h) => ({ date: h.date, name: h.name ?? '', annual: !!h.annual }))
  } else {
    editingSched.value = { name: '', timezone: 'UTC', windows: [], holidays: [] }
    schedName.value = ''
    schedTz.value = 'UTC'
    schedWindows.value = [1, 2, 3, 4, 5].map((d) => ({ dayOfWeek: String(d), start: '09:00', end: '17:00' }))
    schedHolidays.value = []
  }
  schedBefore.value = schedNow.value
}
const opening = ref('')
const openFailure = ref('')
async function editSched(id: string) {
  if (opening.value) return
  opening.value = id
  openFailure.value = ''
  const { data, error } = await getSchedule(id)
  opening.value = ''
  if (data) openSched(data)
  else openFailure.value = error?.message ?? t('error.connection')
}

function addWindow() {
  schedWindows.value.push({ dayOfWeek: '1', start: '09:00', end: '17:00' })
}
function addHoliday() {
  schedHolidays.value.push({ date: '', name: '', annual: false })
}

async function saveSched() {
  if (schedBusy.value || !editingSched.value) return
  schedErrors.value = {}
  schedFailure.value = ''
  const windows: SlaWindow[] = []
  for (let i = 0; i < schedWindows.value.length; i++) {
    const w = schedWindows.value[i]!
    const start = parseMinute(w.start)
    const end = parseMinute(w.end)
    if (start === undefined) schedErrors.value[`windows.${i}.startMinute`] = t('sla.timeFormat')
    if (end === undefined) schedErrors.value[`windows.${i}.endMinute`] = t('sla.timeFormat')
    if (start !== undefined && end !== undefined) {
      windows.push({ dayOfWeek: Number(w.dayOfWeek), startMinute: start, endMinute: end })
    }
  }
  if (Object.keys(schedErrors.value).length) return
  const holidays: SlaHoliday[] = schedHolidays.value.map((h) => ({ date: h.date.trim(), name: h.name.trim(), annual: h.annual }))
  const payload: SlaSchedule = { name: schedName.value.trim(), timezone: schedTz.value.trim(), windows, holidays }
  schedBusy.value = true
  const res = editingSched.value.id ? await updateSchedule(editingSched.value.id, payload) : await createSchedule(payload)
  schedBusy.value = false
  if (!res.ok) {
    schedErrors.value = res.error?.fields ?? {}
    if (!Object.keys(schedErrors.value).length) schedFailure.value = res.error?.message ?? t('error.connection')
    return
  }
  editingSched.value = undefined
  await Promise.all([schedules.load(), definitions.load()])
}

// Delete modal state
const deleting = ref<{ kind: 'definition' | 'schedule'; id: string; name: string }>()
const deleteOpen = computed({ get: () => !!deleting.value, set: (is) => { if (!is) deleting.value = undefined } })
const deleteBusy = ref(false)
const deleteFailure = ref('')
watch(deleteOpen, () => { deleteFailure.value = '' })

async function confirmDelete() {
  if (deleteBusy.value || !deleting.value) return
  deleteBusy.value = true
  const res = deleting.value.kind === 'definition' ? await deleteDefinition(deleting.value.id) : await deleteSchedule(deleting.value.id)
  deleteBusy.value = false
  if (!res.ok) {
    deleteFailure.value = res.error?.message ?? t('error.connection')
    return
  }
  const { kind } = deleting.value
  deleting.value = undefined
  await (kind === 'definition' ? definitions : schedules).load()
}
</script>

<template>
  <PageHeader :title="t('sla.title')">
    <AppButton v-if="selectedTab === 'definitions'" variant="primary" @click="openDef()">{{ t('sla.newDefinition') }}</AppButton>
    <AppButton v-else variant="primary" @click="openSched()">{{ t('sla.newSchedule') }}</AppButton>
  </PageHeader>
  <p class="mb-4 text-muted">{{ t('sla.snapshotNote') }}</p>

  <TabList :label="t('sla.title')" class="mb-4" />
    <TabPanel tab="definitions">
      <FormField class="max-w-sm" :label="t('home.find')"><TextInput v-model="definitions.text.value" type="search" autocomplete="off" /></FormField>
      <EmptyState v-if="definitions.problem.value" :title="t('error.title')" :text="definitions.problem.value"><AppButton @click="definitions.load">{{ t('error.retry') }}</AppButton></EmptyState>
      <LoadingSpinner v-else-if="!definitions.found.value" />
      <EmptyState v-else-if="!definitions.found.value.definitions.length" :title="t(definitions.text.value ? 'picker.none' : 'sla.noneDefinitions')" quiet />
      <div v-else :aria-busy="definitions.loading.value">
      <div role="region" :aria-label="t('sla.tab.definitions')" tabindex="0" class="overflow-x-auto rounded border border-hair">
        <table class="w-full border-collapse text-start">
          <thead>
            <tr class="border-b border-rule bg-tag">
              <th v-for="col in ['table.nameField', 'log.table', 'sla.targetType', 'sla.duration', 'sla.schedule', 'sla.status', 'list.actions']" :key="col" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(col) }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="d in definitions.found.value.definitions" :key="d.id" class="border-b border-hair last:border-0 hover:bg-tag">
              <td class="px-3 py-1 font-bold"><bdi>{{ d.name }}</bdi></td>
              <td class="px-3 py-1"><bdi>{{ d.table }}</bdi></td>
              <td class="px-3 py-1">{{ t(typeLabels[d.targetType]) }}</td>
              <td class="px-3 py-1 whitespace-nowrap">{{ formatDuration(d.durationSeconds) }}</td>
              <td class="px-3 py-1"><bdi>{{ d.scheduleName ? `${d.scheduleName} (${d.timezone})` : t('sla.aroundClock') }}</bdi></td>
              <td class="px-3 py-1">{{ d.active ? t('sla.active') : t('sla.inactive') }}</td>
              <td class="px-3 py-1 whitespace-nowrap">
                <div class="flex gap-2">
                  <AppButton @click="openDef(d)">{{ t('action.edit') }}</AppButton>
                  <AppButton variant="danger" @click="deleting = { kind: 'definition', id: d.id!, name: d.name }">{{ t('action.delete') }}</AppButton>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <PageControl v-model="definitions.page.value" :size="definitions.size" :total="definitions.found.value.total" />
      </div>
    </TabPanel>

    <TabPanel tab="schedules">
      <FormField class="max-w-sm" :label="t('home.find')"><TextInput v-model="schedules.text.value" type="search" autocomplete="off" /></FormField>
      <div role="alert"><p v-if="openFailure" class="mb-2 font-bold text-accent">{{ openFailure }}</p></div>
      <EmptyState v-if="schedules.problem.value" :title="t('error.title')" :text="schedules.problem.value"><AppButton @click="schedules.load">{{ t('error.retry') }}</AppButton></EmptyState>
      <LoadingSpinner v-else-if="!schedules.found.value" />
      <EmptyState v-else-if="!schedules.found.value.schedules.length" :title="t(schedules.text.value ? 'picker.none' : 'sla.noneSchedules')" quiet />
      <div v-else :aria-busy="schedules.loading.value">
      <div role="region" :aria-label="t('sla.tab.schedules')" tabindex="0" class="overflow-x-auto rounded border border-hair">
        <table class="w-full border-collapse text-start">
          <thead>
            <tr class="border-b border-rule bg-tag">
              <th v-for="col in ['table.nameField', 'sla.timezone', 'sla.windows', 'sla.holidays', 'list.actions']" :key="col" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(col) }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="s in schedules.found.value.schedules" :key="s.id" class="border-b border-hair last:border-0 hover:bg-tag">
              <td class="px-3 py-1 font-bold"><bdi>{{ s.name }}</bdi></td>
              <td class="px-3 py-1"><bdi>{{ s.timezone }}</bdi></td>
              <td class="px-3 py-1">{{ n(s.windows) }}</td>
              <td class="px-3 py-1">{{ n(s.holidays) }}</td>
              <td class="px-3 py-1 whitespace-nowrap">
                <div class="flex gap-2">
                  <AppButton :aria-busy="opening === s.id" @click="editSched(s.id)">{{ t('action.edit') }}</AppButton>
                  <AppButton variant="danger" @click="deleting = { kind: 'schedule', id: s.id, name: s.name }">{{ t('action.delete') }}</AppButton>
                </div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <PageControl v-model="schedules.page.value" :size="schedules.size" :total="schedules.found.value.total" />
      </div>
    </TabPanel>

  <!-- Create/Edit Target Definition modal -->
  <AppDialog v-model:open="defOpen" :busy="defBusy" :dirty="defNow !== defBefore" :title="editingDef?.id ? t('sla.editDefinition') : t('sla.newDefinition')">
    <form id="sla-def-form" @submit.prevent="saveDef">
      <FormField :label="t('table.nameField')" :error="defErrors.name"><TextInput v-model="defName" /></FormField>
      <FormRow>
        <FormField :label="t('log.table')" :error="defErrors.table"><SearchInput v-model="defTable" :options="tableOptions" :search="findTaskTables" /></FormField>
        <FormField :label="t('sla.targetType')" :error="defErrors.targetType"><SelectInput v-model="defType" :options="targetTypeOptions" /></FormField>
      </FormRow>
      <FormRow>
        <FormField :label="t('sla.duration')" :error="defErrors.durationSeconds"><TextInput v-model="defAmount" inputmode="numeric" /></FormField>
        <FormField :label="t('sla.unit')"><SelectInput v-model="defUnit" :options="unitOptions" /></FormField>
        <FormField :label="t('sla.warningPercent')" :error="defErrors.warningPercent"><TextInput v-model="defWarning" inputmode="numeric" /></FormField>
      </FormRow>
      <FormField :label="t('sla.schedule')" :error="defErrors.scheduleId"><SearchInput v-model="defSchedule" :options="scheduleOptions" :search="findSchedules" /></FormField>
      <FormField :label="t('sla.startCondition')" :hint="t('sla.conditionHint')" :error="defErrors.startCondition"><TextInput v-model="defStart" /></FormField>
      <FormField :label="t('sla.pauseCondition')" :error="defErrors.pauseCondition"><TextInput v-model="defPause" /></FormField>
      <FormField :label="t('sla.stopCondition')" :error="defErrors.stopCondition"><TextInput v-model="defStop" /></FormField>
      <FormField :label="t('sla.cancelCondition')" :error="defErrors.cancelCondition"><TextInput v-model="defCancel" /></FormField>
      <CheckBox v-model="defActive" :label="t('sla.active')" />
      <div role="alert"><p v-if="defFailure" class="mt-2 font-bold text-accent">{{ defFailure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="sla-def-form" variant="primary" :aria-busy="defBusy">{{ t(defBusy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>

  <!-- Create/Edit Schedule modal -->
  <AppDialog v-model:open="schedOpen" :busy="schedBusy" :dirty="schedNow !== schedBefore" :title="editingSched?.id ? t('sla.editSchedule') : t('sla.newSchedule')">
    <form id="sla-sched-form" @submit.prevent="saveSched">
      <FormField :label="t('table.nameField')" :error="schedErrors.name"><TextInput v-model="schedName" /></FormField>
      <FormField :label="t('sla.timezone')" :hint="t('sla.timezoneHint')" :error="schedErrors.timezone"><TextInput v-model="schedTz" /></FormField>

      <div class="mb-4">
        <div class="mb-2 flex items-center justify-between gap-2">
          <h3 class="font-bold">{{ t('sla.windows') }}</h3>
          <AppButton @click="addWindow">{{ t('sla.addWindow') }}</AppButton>
        </div>
        <p v-if="schedErrors.windows" role="alert" class="mb-2 font-bold text-accent">{{ schedErrors.windows }}</p>
        <div v-for="(w, i) in schedWindows" :key="i" class="mb-2">
          <FormRow>
            <FormField :label="t('sla.weekday')" :error="schedErrors[`windows.${i}.dayOfWeek`]">
              <SelectInput v-model="w.dayOfWeek" :options="weekdayOptions" />
            </FormField>
            <FormField :label="t('sla.startTime')" :error="schedErrors[`windows.${i}.startMinute`]">
              <TextInput v-model="w.start" />
            </FormField>
            <FormField :label="t('sla.endTime')" :error="schedErrors[`windows.${i}.endMinute`]">
              <TextInput v-model="w.end" />
            </FormField>
            <FormActions>
              <AppButton variant="danger" @click="schedWindows.splice(i, 1)">{{ t('action.delete') }}</AppButton>
            </FormActions>
          </FormRow>
        </div>
      </div>

      <div class="mb-4">
        <div class="mb-2 flex items-center justify-between gap-2">
          <h3 class="font-bold">{{ t('sla.holidays') }}</h3>
          <AppButton @click="addHoliday">{{ t('sla.addHoliday') }}</AppButton>
        </div>
        <p v-if="schedErrors.holidays" role="alert" class="mb-2 font-bold text-accent">{{ schedErrors.holidays }}</p>
        <div v-for="(h, i) in schedHolidays" :key="i" class="mb-2">
          <FormRow>
            <FormField :label="t('sla.holidayDate')" :error="schedErrors[`holidays.${i}.date`]">
              <TextInput v-model="h.date" placeholder="YYYY-MM-DD" />
            </FormField>
            <FormField :label="t('sla.holidayName')" :error="schedErrors[`holidays.${i}.name`]">
              <TextInput v-model="h.name" />
            </FormField>
            <FormActions>
              <AppButton variant="danger" @click="schedHolidays.splice(i, 1)">{{ t('action.delete') }}</AppButton>
            </FormActions>
          </FormRow>
          <CheckBox v-model="h.annual" :label="t('sla.holidayAnnual')" />
        </div>
      </div>

      <div role="alert"><p v-if="schedFailure" class="mt-2 font-bold text-accent">{{ schedFailure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" form="sla-sched-form" variant="primary" :aria-busy="schedBusy">{{ t(schedBusy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>

  <!-- Delete confirmation modal -->
  <AppDialog v-model:open="deleteOpen" :busy="deleteBusy" :title="t('sla.deleteQuestion')">
    <p class="wrap-anywhere"><bdi>{{ deleting?.name }}</bdi></p>
    <div role="alert"><p v-if="deleteFailure" class="mt-2 font-bold text-accent">{{ deleteFailure }}</p></div>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="danger" :aria-busy="deleteBusy" @click="confirmDelete">{{ t(deleteBusy ? 'state.deleting' : 'action.delete') }}</AppButton>
    </template>
  </AppDialog>
</template>
