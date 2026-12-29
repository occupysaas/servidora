<script setup lang="ts">
import { onMounted, reactive, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'
import {
  deleteGidoraSettings,
  getGidoraSettings,
  saveGidoraSettings,
  testGidoraConnection,
  type GidoraSettings,
} from './api'

const { t } = useI18n()
const formId = useId()
const { busy, problems, failure, reset, save } = useSave(formId, ['baseUrl', 'email', 'apiToken', 'defaultProject', 'defaultIssueType', 'webhookSecret'])

const loaded = ref<GidoraSettings>()
const loadProblem = ref('')
const form = reactive({
  baseUrl: '',
  email: '',
  apiToken: '',
  defaultProject: '',
  defaultIssueType: 'Bug',
  webhookSecret: '',
})
const savedNotice = ref('')
const testing = ref(false)
const testResult = ref<{ ok: boolean; text: string }>()
const disconnecting = ref(false)
const disconnectBusy = ref(false)
const disconnectFailure = ref('')
const generatedSecret = ref('')

function apply(settings: GidoraSettings) {
  loaded.value = settings
  form.baseUrl = settings.baseUrl
  form.email = settings.email
  form.apiToken = ''
  form.defaultProject = settings.defaultProject
  form.defaultIssueType = settings.defaultIssueType || 'Bug'
  form.webhookSecret = ''
}

async function load() {
  loadProblem.value = ''
  const { data, error } = await getGidoraSettings()
  if (data) apply(data)
  else loadProblem.value = error?.message ?? t('error.text')
}
onMounted(load)

function generateSecret() {
  const bytes = new Uint8Array(24)
  crypto.getRandomValues(bytes)
  const secret = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  form.webhookSecret = secret
  generatedSecret.value = secret
}

async function submit() {
  savedNotice.value = ''
  testResult.value = undefined
  const wrong: Record<string, string> = {}
  if (!form.baseUrl.trim()) wrong.baseUrl = t('record.missing')
  if (!form.email.trim()) wrong.email = t('record.missing')
  if (!form.apiToken.trim() && !loaded.value?.hasToken) wrong.apiToken = t('record.missing')
  const ok = await save(wrong, async () => {
    const reply = await saveGidoraSettings({
      baseUrl: form.baseUrl.trim(),
      email: form.email.trim(),
      apiToken: form.apiToken.trim() || undefined,
      defaultProject: form.defaultProject.trim(),
      defaultIssueType: form.defaultIssueType.trim() || 'Bug',
      webhookSecret: form.webhookSecret || undefined,
    })
    if (reply.data) apply(reply.data)
    return reply
  })
  if (ok) {
    generatedSecret.value = ''
    savedNotice.value = t('gidora.saved')
  }
}

async function runTest() {
  if (testing.value || busy.value) return
  reset()
  savedNotice.value = ''
  testResult.value = undefined
  testing.value = true
  const { data, error } = await testGidoraConnection({
    baseUrl: form.baseUrl.trim() || undefined,
    email: form.email.trim() || undefined,
    apiToken: form.apiToken.trim() || undefined,
  })
  testing.value = false
  if (data?.ok) {
    testResult.value = { ok: true, text: t('gidora.testOk', { name: data.displayName || data.emailAddress }) }
  } else {
    const detail = Object.values(error?.fields ?? {}).join(' ') || error?.message || t('error.connection')
    testResult.value = { ok: false, text: detail }
  }
}

async function clearSecret() {
  if (busy.value || !loaded.value?.configured) return
  savedNotice.value = ''
  const ok = await save({}, async () => {
    const reply = await saveGidoraSettings({
      baseUrl: loaded.value!.baseUrl,
      email: loaded.value!.email,
      defaultProject: loaded.value!.defaultProject,
      defaultIssueType: loaded.value!.defaultIssueType,
      clearWebhookSecret: true,
    })
    // What else was typed isn't saved, and stays.
    if (reply.data) {
      loaded.value = reply.data
      form.webhookSecret = ''
    }
    return reply
  })
  if (ok) {
    generatedSecret.value = ''
    savedNotice.value = t('gidora.saved')
  }
}

async function disconnect() {
  if (disconnectBusy.value) return
  disconnectFailure.value = ''
  disconnectBusy.value = true
  const { ok, error } = await deleteGidoraSettings()
  disconnectBusy.value = false
  if (!ok) {
    disconnectFailure.value = error?.message ?? t('error.connection')
    return
  }
  disconnecting.value = false
  savedNotice.value = ''
  testResult.value = undefined
  generatedSecret.value = ''
  await load()
}
</script>

<template>
  <PageHeader :title="t('gidora.title')" />
  <EmptyState v-if="loadProblem" :title="t('error.title')" :text="loadProblem">
    <AppButton @click="load">{{ t('error.retry') }}</AppButton>
  </EmptyState>
  <LoadingSpinner v-else-if="!loaded" />
  <div v-else class="max-w-3xl space-y-6">
    <p class="text-muted">{{ t('gidora.intro') }}</p>

    <form :id="formId" novalidate @submit.prevent="submit">
      <FormField :label="t('gidora.baseUrl')" :hint="t('gidora.baseUrlHint')" :error="problems.baseUrl">
        <TextInput v-model="form.baseUrl" placeholder="https://gidora.example.com" />
      </FormField>

      <FormRow>
        <FormField :label="t('gidora.email')" :hint="t('gidora.emailHint')" :error="problems.email">
          <TextInput v-model="form.email" type="email" />
        </FormField>
        <FormField
          :label="t('gidora.apiToken')"
          :hint="loaded.hasToken ? t('gidora.tokenKeep') : t('gidora.tokenHint')"
          :error="problems.apiToken"
        >
          <TextInput v-model="form.apiToken" type="password" autocomplete="new-password" />
        </FormField>
      </FormRow>

      <FormRow>
        <FormField :label="t('gidora.defaultProject')" :hint="t('gidora.defaultProjectHint')" :error="problems.defaultProject">
          <TextInput v-model="form.defaultProject" placeholder="OPS" />
        </FormField>
        <FormField :label="t('gidora.defaultIssueType')" :error="problems.defaultIssueType">
          <TextInput v-model="form.defaultIssueType" placeholder="Bug" />
        </FormField>
      </FormRow>

      <section class="mt-6 rounded border border-hair p-4">
        <h2 class="mb-2 text-base">{{ t('gidora.webhookTitle') }}</h2>
        <p class="mb-4 text-sm text-muted">{{ t('gidora.webhookIntro') }}</p>
        <FormField :label="t('gidora.webhookUrl')">
          <TextInput
            :model-value="loaded.webhookUrl"
            readonly
            dir="ltr"
            class="bg-tag font-mono text-sm"
            @focus="($event.target as HTMLInputElement).select()"
          />
        </FormField>
        <FormRow>
          <FormField
            :label="t('gidora.webhookSecret')"
            :hint="loaded.hasWebhookSecret ? t('gidora.secretKeep') : t('gidora.secretHint')"
            :error="problems.webhookSecret"
          >
            <TextInput v-model="form.webhookSecret" type="password" autocomplete="new-password" />
          </FormField>
          <FormActions>
            <AppButton @click="generateSecret">{{ t('gidora.generateSecret') }}</AppButton>
            <AppButton v-if="loaded.hasWebhookSecret" variant="danger" :disabled="busy" @click="clearSecret">{{ t('gidora.clearSecret') }}</AppButton>
          </FormActions>
        </FormRow>
        <p v-if="generatedSecret" class="mt-2 rounded border border-selected-rule bg-selected p-3 text-sm text-selected-ink">
          {{ t('gidora.generatedSecretNotice') }} <code dir="ltr" class="font-bold break-all">{{ generatedSecret }}</code>
        </p>
      </section>

      <div role="alert" class="mt-4">
        <p v-if="failure" class="font-bold text-accent">{{ failure }}</p>
        <p v-else-if="testResult && !testResult.ok" class="font-bold text-accent">{{ testResult.text }}</p>
      </div>
      <div role="status" class="mt-2">
        <p v-if="savedNotice" class="font-bold text-selected-ink">{{ savedNotice }}</p>
        <p v-else-if="testResult?.ok" class="font-bold text-selected-ink">{{ testResult.text }}</p>
      </div>

      <div class="mt-4 flex flex-wrap gap-2">
        <AppButton type="submit" variant="primary" :aria-busy="busy" :disabled="busy || testing">
          {{ t(busy ? 'state.saving' : 'action.save') }}
        </AppButton>
        <AppButton :aria-busy="testing" :disabled="busy || testing" @click="runTest">
          {{ t(testing ? 'gidora.testing' : 'gidora.test') }}
        </AppButton>
        <AppButton v-if="loaded.configured" variant="danger" :disabled="busy || testing" @click="disconnecting = true">
          {{ t('gidora.disconnect') }}
        </AppButton>
      </div>
    </form>

    <AppDialog v-model:open="disconnecting" :busy="disconnectBusy" :title="t('gidora.disconnectQuestion')">
      <p>{{ t('gidora.disconnectText') }}</p>
      <div role="alert"><p v-if="disconnectFailure" class="mt-2 font-bold text-accent">{{ disconnectFailure }}</p></div>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton variant="danger" :aria-busy="disconnectBusy" @click="disconnect">
          {{ t(disconnectBusy ? 'state.deleting' : 'gidora.disconnect') }}
        </AppButton>
      </template>
    </AppDialog>
  </div>
</template>
