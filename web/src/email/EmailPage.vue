<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import SelectInput from '../ui/SelectInput.vue'
import StepControl from '../ui/StepControl.vue'
import TabList from '../ui/TabList.vue'
import TabPanel from '../ui/TabPanel.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { useTabs } from '../ui/tabs'
import {
  formatDomains,
  getEmailSettings,
  isValidDomain,
  listEmailTemplates,
  listInboundLog,
  listOutboundLog,
  parseDomains,
  revokeInboundToken,
  rotateInboundToken,
  saveEmailSettings,
  type EmailSettings,
  type EmailSettingsResponse,
  type EmailTemplate,
  type InboundLogEntry,
  type OutboundLogEntry,
  type UnknownSenderPolicy,
} from './api'
import TemplateDialog from './TemplateDialog.vue'

const { t } = useI18n()
const { moment } = useFields()
const settingsFormId = useId()

const activeTab = ref('settings')
useTabs(
  () => [
    { key: 'settings', label: t('emailAdmin.tabSettings') },
    { key: 'templates', label: t('emailAdmin.tabTemplates') },
    { key: 'activity', label: t('emailAdmin.tabActivity') },
  ],
  activeTab,
)

// Settings state
const settingsData = ref<EmailSettingsResponse>()
const settingsProblem = ref('')
const draft = ref<EmailSettings>({
  enabled: false,
  replyTo: '',
  unknownSender: 'reject',
  allowedDomains: [],
  verifiedBy: '',
  notifyOnCreate: true,
  notifyOnComment: true,
  notifyOnAssign: true,
  notifyOnResolve: true,
})
const domainsText = ref('')
const fieldErrors = ref<Record<string, string>>({})
const saveError = ref('')
const savedNotice = ref(false)
const saving = ref(false)

// Token state
const tokenBusy = ref(false)
const tokenError = ref('')
const createdToken = ref('')
const tokenDialogOpen = computed({
  get: () => !!createdToken.value,
  set: (v) => { if (!v) createdToken.value = '' },
})
const revokeDialogOpen = ref(false)
const copied = ref(false)

// Templates state
const templates = ref<EmailTemplate[]>()
const placeholders = ref<string[]>([])
const templatesProblem = ref('')
const editingTemplate = ref<EmailTemplate>()
const templateDialogOpen = ref(false)

// Activity log state
const logKind = ref<'inbound' | 'outbound'>('inbound')
const logBefore = ref<number>()
const logLoading = ref(false)
const logProblem = ref('')
const inboundEntries = ref<InboundLogEntry[]>()
const outboundEntries = ref<OutboundLogEntry[]>()
const logMore = ref(false)

const unknownSenderOptions = computed(() => [
  { value: 'reject', label: t('emailAdmin.policyReject') },
  { value: 'create_user', label: t('emailAdmin.policyCreateUser') },
  { value: 'guest_incident', label: t('emailAdmin.policyGuest') },
])
const unknownSenderModel = computed({
  get: () => draft.value.unknownSender,
  set: (v: string) => { draft.value.unknownSender = v as UnknownSenderPolicy },
})

async function loadSettings() {
  settingsProblem.value = ''
  const { data, error } = await getEmailSettings()
  if (!data) {
    settingsProblem.value = error?.message ?? t('error.text')
    return
  }
  settingsData.value = data
  draft.value = { ...data.settings, allowedDomains: [...data.settings.allowedDomains] }
  domainsText.value = formatDomains(data.settings.allowedDomains)
}

async function submitSettings() {
  if (saving.value) return
  fieldErrors.value = {}
  saveError.value = ''
  savedNotice.value = false
  const domains = parseDomains(domainsText.value)
  for (const d of domains) {
    if (!isValidDomain(d)) {
      fieldErrors.value.allowedDomains = t('emailAdmin.domainsInvalid')
      return
    }
  }
  saving.value = true
  const { data, error } = await saveEmailSettings({ ...draft.value, allowedDomains: domains })
  saving.value = false
  if (!data) {
    fieldErrors.value = error?.fields ?? {}
    saveError.value = Object.keys(fieldErrors.value).length ? '' : error?.message ?? t('error.connection')
    return
  }
  settingsData.value = data
  draft.value = { ...data.settings, allowedDomains: [...data.settings.allowedDomains] }
  domainsText.value = formatDomains(data.settings.allowedDomains)
  savedNotice.value = true
}

async function generateToken() {
  if (tokenBusy.value) return
  tokenError.value = ''
  copied.value = false
  tokenBusy.value = true
  const { data, error } = await rotateInboundToken()
  tokenBusy.value = false
  if (!data) {
    tokenError.value = error?.message ?? t('error.connection')
    return
  }
  createdToken.value = data.token
  if (settingsData.value) settingsData.value = { ...settingsData.value, hasInboundToken: true }
}

async function confirmRevokeToken() {
  if (tokenBusy.value) return
  tokenError.value = ''
  tokenBusy.value = true
  const { ok, error } = await revokeInboundToken()
  tokenBusy.value = false
  if (!ok) {
    tokenError.value = error?.message ?? t('error.connection')
    return
  }
  revokeDialogOpen.value = false
  if (settingsData.value) settingsData.value = { ...settingsData.value, hasInboundToken: false }
}

async function copyToken() {
  if (!createdToken.value || !navigator.clipboard) return
  try {
    await navigator.clipboard.writeText(createdToken.value)
    copied.value = true
  } catch {
    copied.value = false
  }
}

async function loadTemplates() {
  templatesProblem.value = ''
  const { data, error } = await listEmailTemplates()
  if (!data) {
    templatesProblem.value = error?.message ?? t('error.text')
    return
  }
  templates.value = data.templates
  placeholders.value = data.placeholders
}

function editTemplate(tmpl: EmailTemplate) {
  editingTemplate.value = tmpl
  templateDialogOpen.value = true
}

function onTemplateSaved(updated: EmailTemplate) {
  if (!templates.value) return
  templates.value = templates.value.map((item) => (item.event === updated.event ? updated : item))
}

let logReq = 0
async function loadLog() {
  const now = ++logReq
  logProblem.value = ''
  logLoading.value = true
  if (logKind.value === 'inbound') {
    const { data, error } = await listInboundLog(logBefore.value)
    if (now !== logReq) return
    logLoading.value = false
    if (data) {
      inboundEntries.value = data.entries
      logMore.value = data.more
    } else {
      logProblem.value = error?.message ?? t('error.text')
    }
  } else {
    const { data, error } = await listOutboundLog(logBefore.value)
    if (now !== logReq) return
    logLoading.value = false
    if (data) {
      outboundEntries.value = data.entries
      logMore.value = data.more
    } else {
      logProblem.value = error?.message ?? t('error.text')
    }
  }
}

function selectLogKind(kind: 'inbound' | 'outbound') {
  if (logKind.value === kind) return
  logBefore.value = undefined
  logKind.value = kind
}

watch(
  activeTab,
  (tab) => {
    if (tab === 'settings' && !settingsData.value && !settingsProblem.value) void loadSettings()
    if (tab === 'templates' && !templates.value && !templatesProblem.value) void loadTemplates()
    if (tab === 'activity') void loadLog()
  },
  { immediate: true },
)

watch([logKind, logBefore], () => {
  if (activeTab.value === 'activity') void loadLog()
})

const actionLabels: Record<string, string> = {
  created_incident: 'emailAdmin.actionCreated',
  added_comment: 'emailAdmin.actionCommented',
  ignored_auto: 'emailAdmin.actionIgnoredAuto',
  ignored_loop: 'emailAdmin.actionIgnoredLoop',
  ignored_duplicate: 'emailAdmin.actionIgnoredDuplicate',
  ignored_disabled: 'emailAdmin.actionIgnoredDisabled',
  rejected_unverified: 'emailAdmin.actionRejectedUnverified',
  rejected_unknown_sender: 'emailAdmin.actionRejectedUnknown',
  rejected_inactive_sender: 'emailAdmin.actionRejectedInactive',
  rejected_access: 'emailAdmin.actionRejectedAccess',
  rejected_invalid: 'emailAdmin.actionRejectedInvalid',
}

const statusLabels: Record<string, string> = {
  queued: 'emailAdmin.statusQueued',
  sent: 'emailAdmin.statusSent',
  failed: 'emailAdmin.statusFailed',
  suppressed: 'emailAdmin.statusSuppressed',
}

const oldestLogId = computed(() => {
  if (logProblem.value || !logMore.value) return undefined
  const list = logKind.value === 'inbound' ? inboundEntries.value : outboundEntries.value
  return list?.length ? list.at(-1)!.id : undefined
})
</script>

<template>
  <PageHeader :title="t('emailAdmin.title')" />

  <TabList :label="t('emailAdmin.title')" class="mb-6" />

  <TabPanel tab="settings">
    <EmptyState v-if="settingsProblem" :title="t('error.title')" :text="settingsProblem">
      <AppButton @click="loadSettings">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="!settingsData" />
    <div v-else class="grid max-w-2xl gap-6">
      <section class="rounded border border-hair bg-tag p-4" :aria-label="t('emailAdmin.smtpStatus')">
        <h2 class="mb-2 text-base font-bold">{{ t('emailAdmin.smtpStatus') }}</h2>
        <p v-if="settingsData.smtpConfigured">
          {{ t('emailAdmin.smtpReady', { server: settingsData.smtpServer, from: settingsData.smtpFrom }) }}
        </p>
        <p v-else class="text-muted">{{ t('emailAdmin.smtpMissing') }}</p>
      </section>

      <form :id="settingsFormId" novalidate :inert="saving" @submit.prevent="submitSettings">
        <div class="mb-4">
          <CheckBox
            v-model="draft.enabled"
            :label="t('emailAdmin.enabled')"
            :hint="t('emailAdmin.enabledHint')"
          />
        </div>

        <FormField
          :label="t('emailAdmin.replyTo')"
          :hint="t('emailAdmin.replyToHint')"
          :error="fieldErrors.replyTo"
        >
          <TextInput v-model="draft.replyTo" type="email" autocomplete="off" />
        </FormField>

        <FormField
          :label="t('emailAdmin.verifiedBy')"
          :hint="t('emailAdmin.verifiedByHint')"
          :error="fieldErrors.verifiedBy"
        >
          <TextInput v-model="draft.verifiedBy" dir="ltr" autocomplete="off" :maxlength="253" />
        </FormField>

        <FormField
          :label="t('emailAdmin.unknownSender')"
          :hint="t('emailAdmin.unknownSenderHint')"
          :error="fieldErrors.unknownSender"
        >
          <SelectInput v-model="unknownSenderModel" :options="unknownSenderOptions" />
        </FormField>

        <FormField
          v-if="draft.unknownSender !== 'reject'"
          :label="t('emailAdmin.allowedDomains')"
          :hint="t('emailAdmin.allowedDomainsHint')"
          :error="fieldErrors.allowedDomains"
        >
          <TextArea v-model="domainsText" :maxlength="4000" />
        </FormField>

        <fieldset class="mb-5 rounded border border-hair p-4">
          <legend class="px-1 font-bold">{{ t('emailAdmin.notifications') }}</legend>
          <CheckBox v-model="draft.notifyOnCreate" :label="t('emailAdmin.notifyCreate')" />
          <CheckBox v-model="draft.notifyOnComment" :label="t('emailAdmin.notifyComment')" />
          <CheckBox v-model="draft.notifyOnAssign" :label="t('emailAdmin.notifyAssign')" />
          <CheckBox v-model="draft.notifyOnResolve" :label="t('emailAdmin.notifyResolve')" />
        </fieldset>

        <div role="alert"><p v-if="saveError" class="mb-3 font-bold text-accent">{{ saveError }}</p></div>
        <div role="status"><p v-if="savedNotice" class="mb-3 font-bold text-selected-ink">{{ t('emailAdmin.saved') }}</p></div>

        <AppButton type="submit" variant="primary" :aria-busy="saving">
          {{ t(saving ? 'state.saving' : 'action.save') }}
        </AppButton>
      </form>

      <section class="rounded border border-hair p-4" :aria-label="t('emailAdmin.inboundToken')">
        <h2 class="mb-1 text-base font-bold">{{ t('emailAdmin.inboundToken') }}</h2>
        <p class="mb-3 text-sm text-muted">{{ t('emailAdmin.inboundTokenHint') }}</p>
        <p class="mb-3 font-bold">
          {{ t(settingsData.hasInboundToken ? 'emailAdmin.tokenActive' : 'emailAdmin.tokenNone') }}
        </p>
        <div role="alert"><p v-if="tokenError" class="mb-3 font-bold text-accent">{{ tokenError }}</p></div>
        <div class="flex flex-wrap gap-2">
          <AppButton variant="primary" :aria-busy="tokenBusy" @click="generateToken">
            {{ t(settingsData.hasInboundToken ? 'emailAdmin.tokenRotate' : 'emailAdmin.tokenCreate') }}
          </AppButton>
          <AppButton v-if="settingsData.hasInboundToken" :disabled="tokenBusy" @click="revokeDialogOpen = true">
            {{ t('emailAdmin.tokenRevoke') }}
          </AppButton>
        </div>
      </section>
    </div>
  </TabPanel>

  <TabPanel tab="templates">
    <EmptyState v-if="templatesProblem" :title="t('error.title')" :text="templatesProblem">
      <AppButton @click="loadTemplates">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="!templates" />
    <div v-else role="region" :aria-label="t('emailAdmin.tabTemplates')" tabindex="0" class="overflow-x-auto rounded border border-hair">
      <table class="w-full border-collapse text-start">
        <thead>
          <tr class="border-b border-rule bg-tag">
            <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateName') }}</th>
            <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateEvent') }}</th>
            <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateSubject') }}</th>
            <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateStatus') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="tmpl in templates" :key="tmpl.event" class="border-b border-hair last:border-0 hover:bg-tag">
            <td class="px-3 py-1">
              <button
                type="button"
                class="min-h-9 cursor-pointer text-start font-bold text-accent underline hover:text-accent-hover"
                @click="editTemplate(tmpl)"
              >
                <bdi>{{ tmpl.name }}</bdi>
              </button>
            </td>
            <td class="px-3 py-1 whitespace-nowrap"><code dir="ltr">{{ tmpl.event }}</code></td>
            <td class="max-w-96 px-3 py-1 wrap-anywhere"><bdi>{{ tmpl.subject }}</bdi></td>
            <td class="px-3 py-1 whitespace-nowrap">
              <span
                class="rounded px-2 py-0.5 text-xs font-bold"
                :class="tmpl.enabled ? 'border border-selected-rule bg-selected text-selected-ink' : 'bg-tag text-muted'"
              >
                {{ t(tmpl.enabled ? 'emailAdmin.on' : 'emailAdmin.off') }}
              </span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </TabPanel>

  <TabPanel tab="activity">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-2">
      <div class="flex flex-wrap gap-1 border-b border-hair" role="group" :aria-label="t('emailAdmin.tabActivity')">
        <AppButton variant="tab" :aria-pressed="logKind === 'inbound'" @click="selectLogKind('inbound')">
          {{ t('emailAdmin.inboundLog') }}
        </AppButton>
        <AppButton variant="tab" :aria-pressed="logKind === 'outbound'" @click="selectLogKind('outbound')">
          {{ t('emailAdmin.outboundLog') }}
        </AppButton>
      </div>
      <AppButton :disabled="logLoading" @click="loadLog">{{ t('emailAdmin.refresh') }}</AppButton>
    </div>

    <EmptyState v-if="logProblem" :title="t('error.title')" :text="logProblem">
      <AppButton @click="loadLog">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="logLoading && !(logKind === 'inbound' ? inboundEntries : outboundEntries)" />
    <template v-else-if="logKind === 'inbound'">
      <EmptyState v-if="!inboundEntries?.length" :title="t('emailAdmin.noActivity')" quiet />
      <div v-else :aria-busy="logLoading" role="region" :aria-label="t('emailAdmin.inboundLog')" tabindex="0" class="overflow-x-auto rounded border border-hair">
        <table class="w-full border-collapse text-start">
          <thead>
            <tr class="border-b border-rule bg-tag">
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.colAction') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.colSender') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateSubject') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.colRecord') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.colDetails') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('log.when') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="entry in inboundEntries" :key="entry.id" class="border-b border-hair last:border-0 hover:bg-tag">
              <td class="px-3 py-2 whitespace-nowrap font-bold">{{ t(actionLabels[entry.action] ?? 'emailAdmin.actionRejectedInvalid') }}</td>
              <td class="px-3 py-2 wrap-anywhere"><bdi>{{ entry.sender || '–' }}</bdi></td>
              <td class="max-w-72 px-3 py-2 wrap-anywhere"><bdi>{{ entry.subject || '–' }}</bdi></td>
              <td class="px-3 py-2 whitespace-nowrap">
                <RouterLink
                  v-if="entry.recordId && entry.table"
                  :to="`/records/${entry.table}?open=${entry.table}/${entry.recordId}`"
                  class="inline-flex min-h-9 items-center font-bold text-accent underline hover:text-accent-hover"
                >
                  {{ entry.table }}
                </RouterLink>
                <span v-else>–</span>
              </td>
              <td class="max-w-72 px-3 py-2 text-sm text-muted wrap-anywhere"><bdi>{{ entry.reason || '–' }}</bdi></td>
              <td class="px-3 py-2 whitespace-nowrap"><time :datetime="entry.at">{{ moment(entry.at) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <template v-else>
      <EmptyState v-if="!outboundEntries?.length" :title="t('emailAdmin.noActivity')" quiet />
      <div v-else :aria-busy="logLoading" role="region" :aria-label="t('emailAdmin.outboundLog')" tabindex="0" class="overflow-x-auto rounded border border-hair">
        <table class="w-full border-collapse text-start">
          <thead>
            <tr class="border-b border-rule bg-tag">
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateStatus') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateEvent') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.colRecipient') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.templateSubject') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('emailAdmin.colRecord') }}</th>
              <th scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t('log.when') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="entry in outboundEntries" :key="entry.id" class="border-b border-hair last:border-0 hover:bg-tag">
              <td class="px-3 py-2 whitespace-nowrap font-bold">{{ t(statusLabels[entry.status] ?? 'emailAdmin.statusQueued') }}</td>
              <td class="px-3 py-2 whitespace-nowrap"><code dir="ltr">{{ entry.event }}</code></td>
              <td class="px-3 py-2 wrap-anywhere"><bdi>{{ entry.recipient }}</bdi></td>
              <td class="max-w-72 px-3 py-2 wrap-anywhere"><bdi>{{ entry.subject || '–' }}</bdi><bdi v-if="entry.lastError" class="block text-sm text-muted">{{ entry.lastError }}</bdi></td>
              <td class="px-3 py-2 whitespace-nowrap">
                <RouterLink
                  v-if="entry.recordId && entry.table"
                  :to="`/records/${entry.table}?open=${entry.table}/${entry.recordId}`"
                  class="inline-flex min-h-9 items-center font-bold text-accent underline hover:text-accent-hover"
                >
                  {{ entry.table }}
                </RouterLink>
                <span v-else>–</span>
              </td>
              <td class="px-3 py-2 whitespace-nowrap"><time :datetime="entry.at">{{ moment(entry.at) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
    <StepControl v-model="logBefore" :busy="logLoading" :older="oldestLogId" />
  </TabPanel>

  <TemplateDialog
    v-model:open="templateDialogOpen"
    :template="editingTemplate"
    :placeholders="placeholders"
    @saved="onTemplateSaved"
  />

  <AppDialog v-model:open="tokenDialogOpen" :title="t('emailAdmin.tokenCreatedTitle')">
    <p class="mb-3">{{ t('emailAdmin.tokenCreatedText') }}</p>
    <pre dir="ltr" class="mb-3 rounded bg-tag p-3 wrap-anywhere whitespace-pre-wrap" data-inbound-token>{{ createdToken }}</pre>
    <div role="status"><p v-if="copied" class="font-bold text-selected-ink">{{ t('emailAdmin.tokenCopied') }}</p></div>
    <template #footer="{ close }">
      <AppButton @click="copyToken">{{ t('emailAdmin.tokenCopy') }}</AppButton>
      <AppButton variant="primary" @click="close">{{ t('action.close') }}</AppButton>
    </template>
  </AppDialog>

  <AppDialog v-model:open="revokeDialogOpen" :busy="tokenBusy" :title="t('emailAdmin.tokenRevokeQuestion')">
    <p>{{ t('emailAdmin.tokenRevokeText') }}</p>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" :aria-busy="tokenBusy" @click="confirmRevokeToken">{{ t('emailAdmin.tokenRevoke') }}</AppButton>
    </template>
  </AppDialog>
</template>
