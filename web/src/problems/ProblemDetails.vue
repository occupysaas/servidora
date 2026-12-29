<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import { getForm, saveRecord, type Form, type Row } from '../records/api'
import RecordEditor from '../records/RecordEditor.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import {
  closedState,
  getProblem,
  isReopen,
  otherOpenIncidents,
  resolvedState,
  settlesIncidents,
  shareWorkaround,
  type Problem,
  type ProblemStep,
} from './api'

// Where a problem stands: workflow actions, known-error status, workaround
// sharing, and linked incidents and changes.
const props = defineProps<{ id: string; form: Form; row: Row }>()
const emit = defineEmits<{ moved: []; open: [table: string, id: string] }>()
const { t } = useI18n()
const data = ref<Problem>()
const loadError = ref('')
async function load() {
  const { id } = props
  data.value = undefined
  loadError.value = ''
  const { data: found, error } = await getProblem(id)
  if (props.id !== id) return
  data.value = found
  loadError.value = found ? '' : error?.message ?? t('error.text')
}
watch(() => props.id, load, { immediate: true })

const resolveFormId = useId()
const shareFormId = useId()
const { busy, problems, failure, reset, save } = useSave(resolveFormId, ['resolution_code', 'cause_notes', 'workaround', 'fix_notes'])
const label = (name: string) => props.form.fields.find((f) => f.name === name)?.label ?? name

const resolving = ref(false)
type Resolution = 'resolution_code' | 'cause_notes' | 'workaround' | 'fix_notes'
const noted: Resolution[] = ['cause_notes', 'workaround', 'fix_notes']
const nothing: Record<Resolution, string> = { resolution_code: '', cause_notes: '', workaround: '', fix_notes: '' }
const known = (name: Resolution) => props.row[name]?.value ?? ''
/** Only what the person can read and change is in the form. */
const editable = (name: Resolution) => !!props.row[name] && !!props.form.fields.find((f) => f.name === name)?.write
const resolutionStart = ref({ ...nothing })
const resolution = ref({ ...nothing })
const resolveDirty = computed(() => (Object.keys(nothing) as Resolution[]).some((name) => resolution.value[name] !== resolutionStart.value[name]))
watch(resolving, (is) => {
  if (!is) return
  reset()
  resolutionStart.value = { resolution_code: known('resolution_code') || 'fix_applied', cause_notes: known('cause_notes'), workaround: known('workaround'), fix_notes: known('fix_notes') }
  resolution.value = { ...resolutionStart.value }
})
const resolutionCodes = computed(() => [
  { value: '', label: '–' },
  ...(props.form.fields.find((f) => f.name === 'resolution_code')?.choices ?? []).filter((o) => o.active),
])

async function go(state: string, more: Record<string, string> = {}) {
  if (await save({}, () => saveRecord('problem', props.id, { state, ...more }))) {
    resolving.value = false
    emit('moved')
  }
}
function choose(step: ProblemStep) {
  reset()
  if (step.state === resolvedState) resolving.value = true
  else void go(step.state)
}
/** Sends only what is different, so that it doesn't undo what someone else wrote meanwhile. */
const submitResolve = () =>
  go(resolvedState, Object.fromEntries(Object.entries(resolution.value).filter(([name, value]) => editable(name as Resolution) && value !== known(name as Resolution))))

async function toggleKnownError() {
  if (!data.value) return
  reset()
  if (await save({}, () => saveRecord('problem', props.id, { known_error: data.value!.knownError ? 'false' : 'true' }))) {
    emit('moved')
  }
}

const sharing = ref(false)
const shareInternal = ref('false')
const shareBusy = ref(false)
const shareError = ref('')
const shareNotice = ref('')
watch(sharing, (is) => {
  if (!is) return
  shareInternal.value = 'false'
  shareError.value = ''
})
const audiences = computed(() => [
  { value: 'false', label: t('problem.shareComments') },
  { value: 'true', label: t('problem.shareWorkNotes') },
])
async function submitShare() {
  if (shareBusy.value) return
  shareBusy.value = true
  shareError.value = ''
  const { data: result, error, status } = await shareWorkaround(props.id, shareInternal.value === 'true', data.value!.workaround)
  shareBusy.value = false
  if (!result) {
    shareError.value = error?.message ?? t('error.connection')
    // Shows the new text, so that it can be read before trying again.
    const now = status === 409 ? await getProblem(props.id) : undefined
    if (now?.data) data.value = now.data
    return
  }
  sharing.value = false
  shareNotice.value = t('problem.shareDone', { count: result.updated })
}

const stepLabel = (step: ProblemStep) => {
  if (data.value && isReopen(data.value.stateValue, step.state)) return t('problem.reopen')
  if (step.state === resolvedState) return t('problem.resolve')
  if (step.state === closedState) return t('problem.close')
  return t('problem.goOn', { state: step.label })
}

const childForm = ref<Form>()
const adding = ref(false)
const fetching = ref('')
const addFailed = ref('')
async function addLinked(kind: 'incident' | 'change_request') {
  if (fetching.value) return
  fetching.value = kind
  addFailed.value = ''
  const { data: target, error } = await getForm(kind)
  fetching.value = ''
  if (!target) {
    addFailed.value = error?.message ?? t('error.connection')
    return
  }
  childForm.value = target
  adding.value = true
}
</script>

<template>
  <EmptyState v-if="loadError" class="mb-6" :title="t('error.title')" :text="loadError"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!data" />
  <section v-else class="mb-6 rounded border border-hair p-4">
    <div class="flex flex-wrap items-center gap-2">
      <p class="grow text-lg">
        <template v-if="data.state"><span class="text-muted">{{ t('problem.state') }}: </span>
        <bdi class="font-bold">{{ data.state }}</bdi></template>
        <span v-if="data.knownError" class="ms-2 inline-block rounded border border-rule bg-tag px-2 py-0.5 text-sm font-bold">{{ t('problem.knownError') }}</span>
      </p>
      <template v-if="data.write">
        <AppButton v-for="(step, i) in data.next" :key="step.state" :variant="i === 0 && !isReopen(data.stateValue, step.state) ? 'primary' : 'secondary'" :aria-busy="busy" @click="choose(step)">{{ stepLabel(step) }}</AppButton>
        <AppButton v-if="form.fields.find((f) => f.name === 'known_error')?.write" :aria-busy="busy" @click="toggleKnownError">{{ t(data.knownError ? 'problem.unmarkKnownError' : 'problem.markKnownError') }}</AppButton>
        <AppButton v-if="data.workaround && data.openIncidents > 0" @click="sharing = true">{{ t('problem.shareSubmit') }}</AppButton>
      </template>
    </div>
    <div role="alert"><p v-if="failure && !resolving" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    <div role="status"><p v-if="shareNotice" class="mt-2 font-bold">{{ shareNotice }}</p></div>

    <div class="mt-4 flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-bold">{{ t('problem.incidents') }}</h3>
      <AppButton v-if="data.newIncident" :aria-busy="fetching === 'incident'" @click="addLinked('incident')">{{ t('problem.newIncident') }}</AppButton>
    </div>
    <div role="alert"><p v-if="addFailed" class="font-bold text-accent">{{ addFailed }}</p></div>
    <ul v-if="data.incidents.length">
      <li v-for="inc in data.incidents" :key="inc.id" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-hair py-1 wrap-anywhere">
        <button type="button" class="min-h-6 cursor-pointer text-start text-accent underline hover:text-accent-hover" @click="emit('open', 'incident', inc.id)">
          <bdi>{{ inc.number }}<template v-if="inc.name"> – {{ inc.name }}</template></bdi>
        </button>
        <span class="flex items-center gap-2">
          <span v-if="inc.stateValue === '3' && inc.holdReason === 'awaiting_problem'" class="rounded border border-hair bg-tag px-2 py-0.5 text-sm">{{ t('problem.awaiting') }}</span>
          <bdi :class="inc.active ? 'font-bold' : 'text-muted'">{{ inc.state }}</bdi>
        </span>
      </li>
    </ul>
    <p v-if="data.moreIncidents" class="text-muted">{{ t('problem.moreIncidents') }}</p>

    <div class="mt-4 flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-bold">{{ t('problem.changes') }}</h3>
      <AppButton v-if="data.newChange" :aria-busy="fetching === 'change_request'" @click="addLinked('change_request')">{{ t('problem.newChange') }}</AppButton>
    </div>
    <ul v-if="data.changes.length">
      <li v-for="chg in data.changes" :key="chg.id" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-hair py-1 wrap-anywhere">
        <button type="button" class="min-h-6 cursor-pointer text-start text-accent underline hover:text-accent-hover" @click="emit('open', 'change_request', chg.id)">
          <bdi>{{ chg.number }}<template v-if="chg.name"> – {{ chg.name }}</template></bdi>
        </button>
        <bdi :class="chg.active ? 'font-bold' : 'text-muted'">{{ chg.state }}</bdi>
      </li>
    </ul>
    <p v-if="data.moreChanges" class="text-muted">{{ t('problem.moreChanges') }}</p>

    <AppDialog v-model:open="resolving" :busy="busy" :dirty="resolveDirty" :title="t('problem.resolve')">
      <p v-if="data.openIncidents > 0" class="mb-3 text-muted">{{ settlesIncidents(resolution.resolution_code) ? t('problem.resolveHint', { awaiting: data.awaitingCount, other: otherOpenIncidents(data) }) : t('problem.resolveHintNone', { count: data.openIncidents }) }}</p>
      <form :id="resolveFormId" novalidate @submit.prevent="submitResolve">
        <FormField v-if="editable('resolution_code')" :label="label('resolution_code')" :error="problems.resolution_code"><SelectInput v-model="resolution.resolution_code" :options="resolutionCodes" /></FormField>
        <FormField v-for="name in noted.filter(editable)" :key="name" :label="label(name)" :error="problems[name]"><TextArea v-model="resolution[name]" maxlength="32000" /></FormField>
        <div role="alert"><p v-if="failure && resolving" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="resolveFormId" variant="primary" :aria-busy="busy">{{ t('problem.resolve') }}</AppButton>
      </template>
    </AppDialog>

    <AppDialog v-model:open="sharing" :busy="shareBusy" :title="t('problem.shareQuestion')">
      <p class="mb-3 text-muted">{{ t('problem.shareText', { count: data.openIncidents }) }}</p>
      <p class="mb-3 rounded border border-hair p-3 wrap-anywhere whitespace-pre-wrap" dir="auto">{{ data.workaround }}</p>
      <form :id="shareFormId" novalidate @submit.prevent="submitShare">
        <FormField :label="t('problem.shareAudience')"><SelectInput v-model="shareInternal" :options="audiences" /></FormField>
        <div role="alert"><p v-if="shareError" class="mt-2 font-bold text-accent">{{ shareError }}</p></div>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="shareFormId" variant="primary" :aria-busy="shareBusy">{{ t('problem.shareSubmit') }}</AppButton>
      </template>
    </AppDialog>

    <RecordEditor v-if="childForm" v-model:open="adding" :form="childForm" :given="{ problem_id: id }" @saved="load" />
  </section>
</template>
