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
const resolutionStart = ref({ resolution_code: '', cause_notes: '', workaround: '', fix_notes: '' })
const resolution = ref({ resolution_code: '', cause_notes: '', workaround: '', fix_notes: '' })
const resolveDirty = computed(() =>
  resolution.value.resolution_code !== resolutionStart.value.resolution_code ||
  resolution.value.cause_notes !== resolutionStart.value.cause_notes ||
  resolution.value.workaround !== resolutionStart.value.workaround ||
  resolution.value.fix_notes !== resolutionStart.value.fix_notes,
)
watch(resolving, (is) => {
  if (!is) return
  reset()
  resolutionStart.value = {
    resolution_code: props.row.resolution_code?.value || 'fix_applied',
    cause_notes: props.row.cause_notes?.value ?? '',
    workaround: props.row.workaround?.value ?? '',
    fix_notes: props.row.fix_notes?.value ?? '',
  }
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
const submitResolve = () => go(resolvedState, resolution.value)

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
  const { data: result, error } = await shareWorkaround(props.id, shareInternal.value === 'true')
  shareBusy.value = false
  if (!result) {
    shareError.value = error?.message ?? t('error.connection')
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
const addingKind = ref<'incident' | 'change_request'>()
const adding = computed({ get: () => !!addingKind.value, set: (is) => { if (!is) addingKind.value = undefined } })
const addFailed = ref(false)
const forms = new Map<string, Form>()
async function addLinked(kind: 'incident' | 'change_request') {
  addFailed.value = false
  let target = forms.get(kind)
  if (!target) {
    const reply = await getForm(kind)
    if (reply.data) {
      target = reply.data
      forms.set(kind, target)
    }
  }
  if (!target) {
    addFailed.value = true
    return
  }
  childForm.value = target
  addingKind.value = kind
}
</script>

<template>
  <EmptyState v-if="loadError" class="mb-6" :title="t('error.title')" :text="loadError"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!data" />
  <section v-else class="mb-6 rounded border border-hair p-4">
    <div class="flex flex-wrap items-center gap-2">
      <p class="grow text-lg">
        <span class="text-muted">{{ t('problem.state') }}: </span>
        <bdi class="font-bold">{{ data.state }}</bdi>
        <span v-if="data.knownError" class="ms-2 inline-block rounded border border-rule bg-tag px-2 py-0.5 text-sm font-bold">{{ t('problem.knownError') }}</span>
      </p>
      <template v-if="data.write">
        <AppButton v-for="(step, i) in data.next" :key="step.state" :variant="i === 0 && !isReopen(data.stateValue, step.state) ? 'primary' : 'secondary'" :aria-busy="busy" @click="choose(step)">{{ stepLabel(step) }}</AppButton>
        <AppButton :aria-busy="busy" @click="toggleKnownError">{{ t(data.knownError ? 'problem.unmarkKnownError' : 'problem.markKnownError') }}</AppButton>
        <AppButton v-if="data.hasWorkaround && data.openIncidents > 0" @click="sharing = true">{{ t('problem.shareSubmit') }}</AppButton>
      </template>
    </div>
    <div role="alert"><p v-if="failure && !resolving" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    <div role="status"><p v-if="shareNotice" class="mt-2 font-bold">{{ shareNotice }}</p></div>

    <div class="mt-4 flex flex-wrap items-center justify-between gap-2">
      <h3 class="font-bold">{{ t('problem.incidents') }}</h3>
      <AppButton v-if="data.write" @click="addLinked('incident')">{{ t('problem.newIncident') }}</AppButton>
    </div>
    <div role="alert"><p v-if="addFailed" class="font-bold text-accent">{{ t('error.connection') }}</p></div>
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
      <AppButton v-if="data.write" @click="addLinked('change_request')">{{ t('problem.newChange') }}</AppButton>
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
      <p v-if="data.openIncidents > 0" class="mb-3 text-muted">{{ t('problem.resolveHint', { awaiting: data.awaitingCount, other: otherOpenIncidents(data) }) }}</p>
      <form :id="resolveFormId" novalidate @submit.prevent="submitResolve">
        <FormField :label="label('resolution_code')" :error="problems.resolution_code"><SelectInput v-model="resolution.resolution_code" :options="resolutionCodes" /></FormField>
        <FormField :label="label('cause_notes')" :error="problems.cause_notes"><TextArea v-model="resolution.cause_notes" maxlength="32000" /></FormField>
        <FormField :label="label('workaround')" :error="problems.workaround"><TextArea v-model="resolution.workaround" maxlength="32000" /></FormField>
        <FormField :label="label('fix_notes')" :error="problems.fix_notes"><TextArea v-model="resolution.fix_notes" maxlength="32000" /></FormField>
        <div role="alert"><p v-if="failure && resolving" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="resolveFormId" variant="primary" :aria-busy="busy">{{ t('problem.resolve') }}</AppButton>
      </template>
    </AppDialog>

    <AppDialog v-model:open="sharing" :busy="shareBusy" :title="t('problem.shareQuestion')">
      <p class="mb-3 text-muted">{{ t('problem.shareText', { count: data.openIncidents }) }}</p>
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
