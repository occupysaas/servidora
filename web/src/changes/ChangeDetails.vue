<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import { stateNames } from '../approvals/api'
import { getForm, saveRecord, type Form } from '../records/api'
import { useFields } from '../records/fields'
import RecordEditor from '../records/RecordEditor.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import { getChange, type Change } from './api'

// Where a change stands: what can happen next, who approved it, its tasks and
// what else is planned for the same time.
const props = defineProps<{ id: string; form: Form }>()
const emit = defineEmits<{ moved: []; open: [table: string, id: string] }>()
const planned = '-5', done = '3', cancelled = '4'
const { t } = useI18n()
const { moment } = useFields()
const change = ref<Change>()
const problem = ref('')
async function load() {
  const { id } = props
  change.value = undefined
  problem.value = ''
  const { data, error } = await getChange(id)
  if (props.id !== id) return
  change.value = data
  problem.value = data ? '' : error?.message ?? t('error.text')
}
watch(() => props.id, load, { immediate: true })

const root = useId()
const { busy, problems, failure, reset, save } = useSave(root, ['close_code', 'close_notes'])
const label = (name: string) => props.form.fields.find((f) => f.name === name)?.label ?? name
// Says which fields are missing. They are in the dialog that "Edit" opens.
const missing = computed(() => Object.entries(problems.value).filter(([name]) => !['close_code', 'close_notes'].includes(name)))
async function go(state: string, more: Record<string, string> = {}, wrong: Record<string, string> = {}) {
  if (await save(wrong, () => saveRecord('change_request', props.id, { state, ...more }))) {
    ending.value = closing.value = false
    emit('moved')
  }
}
const ending = ref(false)
const closing = ref(false)
const result = ref({ close_code: '', close_notes: '' })
function choose(state: string) {
  reset()
  if (state === cancelled) ending.value = true
  else if (state === done) closing.value = true
  else void go(state)
}
watch(closing, () => (result.value = { close_code: '', close_notes: '' }))
const close = () => go(done, result.value, {
  close_code: result.value.close_code ? '' : t('record.missing'), close_notes: result.value.close_notes.trim() ? '' : t('record.missing'),
})
const results = computed(() => [{ value: '', label: '–' }, ...(props.form.fields.find((f) => f.name === 'close_code')?.choices ?? []).filter((o) => o.active)])
const name = (step: { state: string; label: string }) => (step.state === planned ? t('change.back') : step.state === cancelled ? t('change.cancel') : step.state === done ? t('change.close') : t('change.goOn', { state: step.label }))

const taskForm = ref<Form>()
const adding = ref(false)
const failed = ref(false)
async function addTask() {
  taskForm.value ??= (await getForm('change_task')).data
  failed.value = !taskForm.value
  adding.value = !!taskForm.value
}
</script>

<template>
  <EmptyState v-if="problem" class="mb-6" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!change" />
  <section v-else class="mb-6 rounded border border-hair p-4">
    <div class="flex flex-wrap items-center gap-2">
      <p class="grow text-lg"><span class="text-muted">{{ t('change.state') }}: </span><bdi class="font-bold">{{ change.state }}</bdi></p>
      <AppButton v-for="(step, i) in change.next" :key="step.state" :variant="step.state === cancelled ? 'danger' : i === 0 && step.state !== planned ? 'primary' : 'secondary'" :aria-busy="busy" @click="choose(step.state)">{{ name(step) }}</AppButton>
    </div>
    <div role="alert"><template v-if="failure && !closing && !ending"><p v-for="[name, text] in missing" :key="name" class="mt-2 font-bold text-accent"><bdi>{{ label(name) }}</bdi>: {{ text }}</p><p v-if="!missing.length" class="mt-2 font-bold text-accent">{{ failure }}</p></template></div>
    <template v-if="change.approvals.length">
      <h3 class="mt-4 font-bold">{{ t('approval.title') }}</h3>
      <ul>
        <li v-for="(a, i) in change.approvals" :key="i" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-hair py-1 wrap-anywhere">
          <span><bdi>{{ a.name }}</bdi><span v-if="a.reason" class="block text-sm text-muted" dir="auto">{{ a.reason }}</span></span>
          <span class="font-bold">{{ t(stateNames[a.state]) }}</span>
        </li>
      </ul>
    </template>
    <div class="mt-4 flex flex-wrap items-center justify-between gap-2"><h3 class="font-bold">{{ t('change.tasks') }}</h3><AppButton v-if="change.next.length" @click="addTask">{{ t('change.newTask') }}</AppButton></div>
    <div role="alert"><p v-if="failed" class="font-bold text-accent">{{ t('error.connection') }}</p></div>
    <ul v-if="change.tasks.length">
      <li v-for="task in change.tasks" :key="task.id" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-hair py-1 wrap-anywhere">
        <button type="button" class="min-h-6 cursor-pointer text-start text-accent underline hover:text-accent-hover" @click="emit('open', 'change_task', task.id)"><bdi>{{ task.name || task.number || '–' }}</bdi></button>
        <bdi :class="task.active ? 'font-bold' : 'text-muted'">{{ task.state }}</bdi>
      </li>
    </ul>
    <p v-if="change.moreTasks" class="text-muted">{{ t('change.moreTasks') }}</p>
    <template v-if="change.clashes.length">
      <h3 class="mt-4 font-bold">{{ t('change.clashes') }}</h3>
      <p class="text-muted">{{ t('change.clashesText') }}<template v-if="change.more"> {{ t('change.moreClashes') }}</template></p>
      <ul>
        <li v-for="other in change.clashes" :key="other.id" class="flex min-h-11 flex-wrap items-center justify-between gap-2 border-b border-hair py-1 wrap-anywhere">
          <span><button type="button" class="min-h-6 cursor-pointer text-start text-accent underline hover:text-accent-hover" @click="emit('open', 'change_request', other.id)"><bdi>{{ other.name || other.number || '–' }}</bdi></button><span class="block text-sm text-muted">{{ moment(other.start) }} – {{ moment(other.end) }}</span></span>
          <span v-if="other.same" class="font-bold text-accent">{{ t('change.same') }}</span>
        </li>
      </ul>
    </template>
    <AppDialog v-model:open="ending" :busy="busy" :title="t('change.cancelQuestion')">
      <p>{{ t('change.cancelText') }}</p>
      <div role="alert"><p v-if="failure && ending" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      <template #footer="{ close: leave }">
        <AppButton @click="leave">{{ t('action.close') }}</AppButton>
        <AppButton variant="danger" :aria-busy="busy" @click="go(cancelled)">{{ t('change.cancel') }}</AppButton>
      </template>
    </AppDialog>
    <AppDialog v-model:open="closing" :busy="busy" :dirty="!!(result.close_code || result.close_notes)" :title="t('change.close')">
      <form :id="root" novalidate @submit.prevent="close">
        <FormField :label="label('close_code')" :error="problems.close_code"><SelectInput v-model="result.close_code" :options="results" /></FormField>
        <FormField :label="label('close_notes')" :error="problems.close_notes"><TextArea v-model="result.close_notes" maxlength="32000" /></FormField>
        <div role="alert"><p v-if="failure && closing" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      </form>
      <template #footer="{ close: leave }">
        <AppButton @click="leave">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="root" variant="primary" :aria-busy="busy">{{ t('change.close') }}</AppButton>
      </template>
    </AppDialog>
    <RecordEditor v-if="taskForm" v-model:open="adding" :form="taskForm" :given="{ change_request: id }" @saved="load" />
  </section>
</template>
