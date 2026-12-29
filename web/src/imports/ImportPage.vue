<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { previewImport, runImport, type PreviewResult, type RunResult } from './api'

const { t } = useI18n()

const table = ref('task')
const format = ref('csv')
const content = ref('')
const matchColumn = ref('')
const mapping = ref<Record<string, string>>({})
const preview = ref<PreviewResult | null>(null)
const result = ref<RunResult | null>(null)
const error = ref('')
const busy = ref(false)

const formatOptions = [
  { value: 'csv', label: 'CSV' },
  { value: 'json', label: 'JSON' },
]

const matchOptions = computed(() => [
  { value: '', label: t('imports.none') },
  ...(preview.value?.headers.map((h) => ({ value: h, label: h })) ?? []),
])

const fieldOptions = computed(() => [
  { value: '', label: t('imports.skip') },
  ...(preview.value?.fields.map((f) => ({ value: f.name, label: `${f.label} (${f.name})` })) ?? []),
])

async function onFileSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) return
  if (file.name.toLowerCase().endsWith('.json')) format.value = 'json'
  else format.value = 'csv'
  content.value = await file.text()
}

async function doPreview() {
  busy.value = true
  error.value = ''
  result.value = null
  const fmt = format.value === 'json' ? 'json' : 'csv'
  const reply = await previewImport(table.value.trim(), fmt, content.value)
  busy.value = false
  if (!reply.ok || !reply.data) {
    error.value = reply.error?.message || t('imports.failed')
    return
  }
  preview.value = reply.data
  mapping.value = { ...reply.data.suggested_mapping }
  matchColumn.value = reply.data.suggested_match
}

async function doRun() {
  busy.value = true
  error.value = ''
  const fmt = format.value === 'json' ? 'json' : 'csv'
  const reply = await runImport(table.value.trim(), fmt, content.value, mapping.value, matchColumn.value)
  busy.value = false
  if (!reply.ok || !reply.data) {
    error.value = reply.error?.message || t('imports.failed')
    return
  }
  result.value = reply.data
}
</script>

<template>
  <section class="mx-auto max-w-4xl space-y-6 p-4 sm:p-6">
    <PageHeader :title="t('imports.title')" />

    <form class="space-y-4" @submit.prevent="doPreview">
      <div class="grid gap-4 sm:grid-cols-2">
        <FormField :label="t('imports.table')">
          <TextInput v-model="table" required />
        </FormField>
        <FormField :label="t('imports.format')">
          <SelectInput v-model="format" :options="formatOptions" />
        </FormField>
      </div>

      <FormField :label="t('imports.file')">
        <input type="file" accept=".csv,.json,text/csv,application/json" class="block w-full text-sm" @change="onFileSelected" />
      </FormField>

      <FormField :label="t('imports.content')">
        <TextArea v-model="content" :rows="6" />
      </FormField>

      <div class="flex items-center gap-3">
        <AppButton type="submit" :disabled="busy">{{ t('imports.preview') }}</AppButton>
        <LoadingSpinner v-if="busy" />
      </div>
    </form>

    <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>

    <div v-if="preview" class="space-y-4 border-t pt-4">
      <h2 class="text-base font-semibold">{{ t('imports.mapping', { count: preview.total_rows }) }}</h2>

      <FormField :label="t('imports.matchColumn')">
        <SelectInput v-model="matchColumn" :options="matchOptions" />
      </FormField>

      <div class="grid gap-3 sm:grid-cols-2">
        <FormField v-for="h in preview.headers" :key="h" :label="h">
          <SelectInput v-model="mapping[h]" :options="fieldOptions" />
        </FormField>
      </div>

      <AppButton type="button" :disabled="busy" @click="doRun">{{ t('imports.run') }}</AppButton>
    </div>

    <div v-if="result" role="status" class="space-y-2 border-t pt-4 text-sm">
      <p>{{ t('imports.summary', { created: result.created, updated: result.updated, skipped: result.skipped }) }}</p>
      <ul v-if="result.errors?.length" class="list-disc pl-5 text-red-600 dark:text-red-400">
        <li v-for="(msg, i) in result.errors" :key="i">{{ msg }}</li>
      </ul>
    </div>
  </section>
</template>
