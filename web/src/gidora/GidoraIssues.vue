<script setup lang="ts">
import { computed, reactive, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import type { Row } from '../records/api'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import {
  createRecordGidoraIssue,
  getGidoraIssueTypes,
  getGidoraProjects,
  getRecordGidoraIssues,
  safeLink,
  statusTone,
  syncGidoraIssue,
  unlinkGidoraIssue,
  type GidoraIssue,
  type GidoraIssueType,
  type GidoraProject,
  type RecordGidoraIssues,
} from './api'

const props = defineProps<{ table: string; id: string; row: Row }>()
const { t } = useI18n()
const { moment } = useFields()

const state = ref<RecordGidoraIssues>()
const loadProblem = ref('')
const syncingId = ref('')
const syncProblem = ref('')

let loadSeq = 0
async function load() {
  const seq = ++loadSeq
  loadProblem.value = ''
  syncProblem.value = ''
  const { data, error } = await getRecordGidoraIssues(props.table, props.id)
  if (seq !== loadSeq) return
  if (data) state.value = data
  else loadProblem.value = error?.message ?? t('error.text')
}
watch(() => `${props.table}/${props.id}`, load, { immediate: true })

const visible = computed(() => !!loadProblem.value || !!state.value?.configured || (state.value?.issues.length ?? 0) > 0)

// Create Gidora issue modal
const headingId = useId()
const createFormId = useId()
const { busy: creating, problems, failure, reset, save } = useSave(createFormId, ['projectKey', 'issueType', 'summary', 'description'])
const createOpen = ref(false)
const metaLoading = ref(false)
const typesLoading = ref(false)
const metaProblem = ref('')
const projects = ref<GidoraProject[]>([])
const issueTypes = ref<GidoraIssueType[]>([])
const draft = reactive({ projectKey: '', issueType: 'Bug', summary: '', description: '' })
const now = computed(() => JSON.stringify([draft.summary, draft.description]))
const start = ref('')

// A default that isn't in the list stays chosen, so that no other team gets the issue by accident.
const projectOptions = computed(() => [
  ...(projects.value.some((p) => p.key === draft.projectKey) ? [] : [{ value: draft.projectKey, label: draft.projectKey || '–' }]),
  ...projects.value.map((p) => ({ value: p.key, label: `${p.key} – ${p.name}` })),
])
const typeOptions = computed(() =>
  issueTypes.value.length
    ? issueTypes.value.map((it) => ({ value: it.name, label: it.name }))
    : [{ value: draft.issueType || 'Bug', label: draft.issueType || 'Bug' }],
)

function defaultSummary() {
  const number = props.row.number?.display_value || props.row.number?.value || ''
  const shortDesc = props.row.short_description?.display_value || props.row.short_description?.value || ''
  if (number && shortDesc) return `${number}: ${shortDesc}`
  return shortDesc || number
}

let typesSeq = 0
async function loadTypes(projectKey: string) {
  const seq = ++typesSeq
  issueTypes.value = []
  typesLoading.value = !!projectKey
  if (!projectKey) return
  const { data } = await getGidoraIssueTypes(projectKey)
  if (seq !== typesSeq) return
  typesLoading.value = false
  if (data) {
    issueTypes.value = data.issueTypes
    if (data.issueTypes.length && !data.issueTypes.some((it) => it.name === draft.issueType)) {
      draft.issueType = data.issueTypes.find((it) => it.name.toLowerCase() === 'bug')?.name ?? data.issueTypes[0]!.name
    }
  }
}

async function openCreate() {
  reset()
  metaProblem.value = ''
  draft.projectKey = state.value?.defaultProject ?? ''
  draft.issueType = state.value?.defaultIssueType || 'Bug'
  draft.summary = defaultSummary()
  draft.description = props.row.description?.display_value || props.row.description?.value || ''
  start.value = now.value
  createOpen.value = true
  metaLoading.value = true
  const { data, error } = await getGidoraProjects()
  metaLoading.value = false
  if (data) {
    projects.value = data.projects
    if (!draft.projectKey && data.projects.length === 1) draft.projectKey = data.projects[0]!.key
  } else {
    metaProblem.value = error?.message ?? t('error.connection')
  }
}

watch([createOpen, () => draft.projectKey], ([open, key]) => { if (open) void loadTypes(key) })

async function createIssue() {
  const wrong: Record<string, string> = {}
  if (!draft.projectKey.trim()) wrong.projectKey = t('record.missing')
  if (!draft.summary.trim()) wrong.summary = t('record.missing')
  const ok = await save(wrong, () =>
    createRecordGidoraIssue(props.table, props.id, {
      projectKey: draft.projectKey.trim(),
      issueType: draft.issueType.trim() || 'Bug',
      summary: draft.summary.trim(),
      description: draft.description,
    }),
  )
  if (ok) {
    createOpen.value = false
    await load()
  }
}

async function refresh(issue: GidoraIssue) {
  if (syncingId.value) return
  syncProblem.value = ''
  syncingId.value = issue.id
  const { data, error } = await syncGidoraIssue(issue.id)
  syncingId.value = ''
  if (data && state.value) {
    state.value = {
      ...state.value,
      issues: state.value.issues.map((item) => (item.id === data.id ? data : item)),
    }
  } else {
    syncProblem.value = error?.message ?? t('error.connection')
  }
}

// Unlink modal
const unlinking = ref<GidoraIssue>()
const unlinkOpen = computed({ get: () => !!unlinking.value, set: (v) => { if (!v) unlinking.value = undefined } })
const unlinkBusy = ref(false)
const unlinkProblem = ref('')
async function confirmUnlink() {
  if (!unlinking.value || unlinkBusy.value) return
  unlinkProblem.value = ''
  unlinkBusy.value = true
  const { ok, error } = await unlinkGidoraIssue(unlinking.value.id)
  unlinkBusy.value = false
  if (!ok) {
    unlinkProblem.value = error?.message ?? t('error.connection')
    return
  }
  unlinking.value = undefined
  await load()
}
</script>

<template>
  <section v-if="visible" :aria-labelledby="headingId" class="mb-6 rounded border border-hair p-4">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <h3 :id="headingId" class="text-lg font-bold">{{ t('gidora.issuesTitle') }}</h3>
      <AppButton v-if="state?.canCreate" variant="primary" @click="openCreate">{{ t('gidora.createIssue') }}</AppButton>
    </div>

    <div role="alert">
      <p v-if="loadProblem" class="mt-2 font-bold text-accent">{{ loadProblem }}</p>
      <p v-if="syncProblem" class="mt-2 font-bold text-accent">{{ syncProblem }}</p>
    </div>

    <p v-if="state && !state.issues.length" class="mt-2 text-muted">{{ t('gidora.noIssues') }}</p>

    <ul v-else-if="state" class="mt-3 divide-y divide-hair">
      <li v-for="issue in state.issues" :key="issue.id" class="flex flex-wrap items-center justify-between gap-3 py-2">
        <div class="min-w-0 grow">
          <div class="flex flex-wrap items-center gap-2">
            <a
              v-if="safeLink(issue.issueUrl)"
              :href="safeLink(issue.issueUrl)"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex min-h-6 items-center font-bold text-accent underline hover:text-accent-hover"
            >{{ issue.issueKey }}</a>
            <span v-else class="font-bold">{{ issue.issueKey }}</span>
            <span
              class="inline-flex items-center rounded border px-2 py-0.5 text-xs font-bold"
              :class="statusTone(issue.statusCategory, issue.deletedInGidora)"
            >
              {{ issue.deletedInGidora ? t('gidora.deleted') : (issue.statusName || '–') }}
            </span>
            <span v-if="issue.issueType" class="text-xs text-muted">{{ issue.issueType }}</span>
            <span v-if="issue.resolutionName" class="text-xs text-muted">· {{ issue.resolutionName }}</span>
          </div>
          <p class="mt-1 wrap-anywhere" dir="auto"><bdi>{{ issue.summary }}</bdi></p>
          <p class="text-xs text-muted">
            {{ t('gidora.syncedAt', { time: moment(issue.syncedAt) }) }}
            <template v-if="issue.createdBy"> · {{ t('gidora.createdBy', { name: issue.createdBy }) }}</template>
          </p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <AppButton
            v-if="state.configured"
            :aria-busy="syncingId === issue.id"
            :disabled="!!syncingId"
            @click="refresh(issue)"
          >
            {{ t(syncingId === issue.id ? 'gidora.syncing' : 'gidora.refresh') }}
          </AppButton>
          <AppButton v-if="state.canUnlink" variant="danger" @click="unlinking = issue">
            {{ t('gidora.unlink') }}
          </AppButton>
        </div>
      </li>
    </ul>

    <AppDialog v-model:open="createOpen" :busy="creating" :dirty="now !== start" :title="t('gidora.createIssue')">
      <LoadingSpinner v-if="metaLoading" />
      <form v-else :id="createFormId" novalidate @submit.prevent="createIssue">
        <div role="alert"><p v-if="metaProblem" class="mb-3 font-bold text-accent">{{ metaProblem }}</p></div>
        <FormRow>
          <FormField :label="t('gidora.project')" :error="problems.projectKey">
            <SelectInput v-if="projects.length" v-model="draft.projectKey" :options="projectOptions" />
            <TextInput v-else v-model="draft.projectKey" placeholder="OPS" />
          </FormField>
          <FormField :label="t('gidora.issueType')" :error="problems.issueType">
            <SelectInput v-model="draft.issueType" :options="typeOptions" :disabled="typesLoading" />
          </FormField>
        </FormRow>
        <FormField :label="t('gidora.summary')" :error="problems.summary">
          <TextInput v-model="draft.summary" maxlength="255" />
        </FormField>
        <FormField :label="t('gidora.description')" :error="problems.description">
          <TextArea v-model="draft.description" maxlength="20000" />
        </FormField>
        <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="createFormId" variant="primary" :aria-busy="creating" :disabled="metaLoading || typesLoading || creating">
          {{ t(creating ? 'state.saving' : 'gidora.createIssue') }}
        </AppButton>
      </template>
    </AppDialog>

    <AppDialog v-model:open="unlinkOpen" :busy="unlinkBusy" :title="t('gidora.unlinkQuestion')">
      <p class="wrap-anywhere"><bdi>{{ unlinking?.issueKey }}</bdi>: <bdi>{{ unlinking?.summary }}</bdi></p>
      <p class="mt-2 text-muted">{{ t('gidora.unlinkText') }}</p>
      <div role="alert"><p v-if="unlinkProblem" class="mt-2 font-bold text-accent">{{ unlinkProblem }}</p></div>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :aria-busy="unlinkBusy" @click="confirmUnlink">
          {{ t(unlinkBusy ? 'state.deleting' : 'gidora.unlink') }}
        </AppButton>
      </template>
    </AppDialog>
  </section>
</template>
