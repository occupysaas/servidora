<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { findTables } from '../admin/api'
import { focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import CheckBox from '../ui/CheckBox.vue'
import FileInput from '../ui/FileInput.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { decode, previewImport, runImport, type File as Source, type Part, type Preview } from './api'

// Brings an exported file into a table: choose, match the columns, check, import.
const largest = 10 * 2 ** 20
const { t, n } = useI18n()
const table = ref('')
const file = ref<File>()
const problems = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref<'' | 'reading' | 'checking' | 'importing'>('')
const source = ref<Source>()
const preview = ref<Preview>()
const lines = reactive<{ field: string; match: boolean }[]>([])
const checked = ref<Part>()
const done = ref<Part>()
let gone = false
onBeforeUnmount(() => (gone = true))

function restart() {
  preview.value = source.value = checked.value = done.value = undefined
  failure.value = ''
}
const changed = () => { checked.value = done.value = undefined }
const fields = computed(() => [{ value: '', label: t('imports.skip') }, ...(preview.value?.fields.map((f) => ({ value: f.name, label: `${f.label} (${f.name})` })) ?? [])])
const missing = computed(() => preview.value?.fields.filter((f) => f.mandatory && !lines.some((l) => l.field === f.name)).map((f) => f.label) ?? [])
const choice = () => {
  const columns = preview.value!.columns
  return {
    mapping: Object.fromEntries(columns.flatMap((c, i) => (lines[i]!.field ? [[c.name, lines[i]!.field]] : []))),
    // The best one first.
    match: columns.filter((_, i) => lines[i]!.match).map((c) => c.name).sort((a, b) => Number(/^sys_id$/i.test(b)) - Number(/^sys_id$/i.test(a))),
  }
}
const say = (error?: { message: string; fields?: Record<string, string> }) => {
  failure.value = Object.values(error?.fields ?? {}).join(' ') || (error?.message ?? t('error.connection'))
}

async function read() {
  if (busy.value) return
  restart()
  problems.value = { ...(!table.value && { table: t('record.missing') }), ...(!file.value ? { file: t('record.missing') } : file.value.size > largest ? { file: t('imports.large') } : {}) }
  if (Object.keys(problems.value).length) return focusError('#import')
  busy.value = 'reading'
  const next: Source = { table: table.value, format: /\.json$/i.test(file.value!.name) ? 'json' : 'csv', content: decode(await file.value!.arrayBuffer()) }
  const { data, error } = await previewImport(next)
  busy.value = ''
  if (!data) return say(error)
  lines.splice(0, lines.length, ...data.columns.map((c) => ({ field: c.field ?? '', match: c.match })))
  source.value = next
  preview.value = data
}
async function check() {
  if (busy.value) return
  changed()
  failure.value = ''
  busy.value = 'checking'
  const { data, error } = await runImport(source.value!, choice(), 0, true)
  busy.value = ''
  if (data) checked.value = data
  else say(error)
}
const unfinished = computed(() => !!done.value && done.value.next < done.value.rows)
async function run() {
  if (busy.value) return
  failure.value = ''
  busy.value = 'importing'
  const chosen = choice()
  // After an interruption it goes on, and doesn't bring the first rows again.
  const sum: Part = unfinished.value ? { ...done.value! } : { rows: preview.value!.rows, next: 0, created: 0, updated: 0, failed: 0, problems: [] }
  while (!gone && sum.next < sum.rows) {
    const { data, error } = await runImport(source.value!, chosen, sum.next)
    if (!data) {
      say(error)
      break
    }
    sum.next = data.next
    for (const key of ['created', 'updated', 'failed'] as const) sum[key] += data[key]
    sum.problems = [...sum.problems, ...data.problems].slice(0, 100)
    done.value = { ...sum }
  }
  busy.value = ''
}
</script>

<template>
  <PageHeader :title="t('imports.title')" />
  <p class="mb-4 max-w-3xl">{{ t('imports.text') }}</p>
  <form id="import" novalidate @submit.prevent="read">
    <FormRow>
      <FormField :label="t('imports.table')" :error="problems.table"><SearchInput v-model="table" :search="findTables" :disabled="!!busy" @update:model-value="restart" /></FormField>
      <FormField :label="t('imports.file')" :hint="t('imports.kinds')" :error="problems.file"><FileInput accept=".csv,.json,text/csv,application/json" :disabled="!!busy" @choose="(f) => { file = f; restart() }" /></FormField>
    </FormRow>
    <AppButton type="submit" :variant="preview ? 'secondary' : 'primary'" :disabled="!!busy">{{ t('imports.read') }}</AppButton>
  </form>
  <LoadingSpinner v-if="busy === 'reading'" />

  <section v-if="preview" class="mt-8" aria-labelledby="columns">
    <h2 id="columns" class="mb-2 text-xl">{{ t('imports.columns') }}</h2>
    <p class="mb-4 max-w-3xl">{{ t('imports.columnsText', { count: n(preview.rows) }) }}</p>
    <fieldset :disabled="!!busy" aria-labelledby="columns"><ul class="grid gap-3">
      <li v-for="(c, i) in preview.columns" :key="c.name" class="rounded border border-hair p-3">
        <FormRow>
          <FormField :label="c.name" :hint="c.sample.length ? t('imports.sample', { values: c.sample.slice(0, 3).join(' · ') }) : t('imports.noValues')"><SelectInput v-model="lines[i]!.field" :options="fields" @update:model-value="changed" /></FormField>
          <FormActions><CheckBox v-model="lines[i]!.match" :label="t('imports.match')" @update:model-value="changed"><span class="sr-only">{{ c.name }}: </span>{{ t('imports.match') }}</CheckBox></FormActions>
        </FormRow>
      </li>
    </ul></fieldset>
    <p v-if="missing.length" class="mt-4">{{ t('imports.missing', { fields: missing.join(', ') }) }}</p>
    <p v-if="!lines.some((l) => l.match)" class="mt-4 font-bold">{{ t('imports.always') }}</p>
    <div class="mt-4 flex flex-wrap gap-2">
      <AppButton :variant="checked ? 'secondary' : 'primary'" :disabled="!!busy || unfinished" @click="check">{{ t('imports.check') }}</AppButton>
      <AppButton v-if="checked" variant="primary" :disabled="!!busy" @click="run">{{ t('imports.run', { count: n(preview.rows - (unfinished ? done!.next : 0)) }) }}</AppButton>
    </div>
  </section>
  <LoadingSpinner v-if="busy === 'checking' || busy === 'importing'" />

  <div role="alert"><p v-if="failure" class="mt-4 font-bold text-accent">{{ failure }}</p></div>
  <section v-if="done ?? checked" role="status" class="mt-6" aria-labelledby="result">
    <h2 id="result" class="mb-2 text-xl">{{ done ? (done.next < done.rows ? t('imports.progress', { next: n(done.next), rows: n(done.rows) }) : t('imports.done')) : t('imports.checked', { count: n(checked!.next) }) }}</h2>
    <p>{{ t('imports.counts', { created: n((done ?? checked)!.created), updated: n((done ?? checked)!.updated), failed: n((done ?? checked)!.failed) }) }}</p>
    <ul v-if="(done ?? checked)!.problems.length" class="mt-2 list-disc ps-6">
      <li v-for="p in (done ?? checked)!.problems" :key="p.row"><b>{{ t('imports.row', { row: n(p.row) }) }}</b> <bdi>{{ p.text }}</bdi></li>
    </ul>
    <p v-if="(done ?? checked)!.failed > (done ?? checked)!.problems.length" class="mt-2">{{ t('imports.more') }}</p>
    <p v-if="done && done.next === done.rows && done.failed" class="mt-2">{{ t('imports.again') }}</p>
    <AppButton v-if="done && done.next === done.rows" class="mt-4" :to="`/records/${source!.table}`">{{ t('imports.show') }}</AppButton>
  </section>
</template>
