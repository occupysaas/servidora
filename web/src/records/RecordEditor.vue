<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import { saveRecord, type Field, type Form, type Row } from './api'
import { isLong, partsOf, toLocal, toUTC } from './fields'
import ValueInput from './ValueInput.vue'

// Adds a record, or changes `record`. It sends only what the person changed, so
// that two people can change different fields at the same time.
const props = defineProps<{ form: Form; record?: Row; /** What a new record starts with, besides the defaults. */ given?: Record<string, string> }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [id: string] }>()
const { t } = useI18n()
// Several of these dialogs can be on a page, and each button names its form.
const id = useId()
const parts = computed(() => partsOf(props.form, (f) => !!f.write))
const fields = computed(() => parts.value.flatMap((p) => p.fields))
const before = ref<Record<string, string>>({})
const values = ref<Record<string, string>>({})
const problems = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)
const changed = computed(() => fields.value.filter((f) => values.value[f.name] !== before.value[f.name]))

function start(f: Field) {
  const value = props.record?.[f.name]?.value ?? ''
  if (f.type === 'journal') return '' // entries are only added
  if (props.record) return f.type === 'date_time' ? toLocal(value) : value
  if (props.given?.[f.name] !== undefined) return props.given[f.name]!
  // The server fills in the time and the person.
  return f.default && !['now', 'me'].includes(f.default) ? f.default : f.type === 'yes_no' ? 'false' : ''
}
watch(open, (is) => {
  if (!is) return
  before.value = Object.fromEntries(fields.value.map((f) => [f.name, start(f)]))
  values.value = { ...before.value }
  problems.value = {}
  failure.value = ''
}, { immediate: true })

/** The server fills this in if it stays empty. */
const numbered = (f: Field) => !props.record && props.form.numbers && f.name === 'number'
function check(f: Field) {
  const value = values.value[f.name]?.trim() ?? ''
  if (!value) return f.mandatory && !numbered(f) && !(f.type === 'journal' && props.record) ? t('record.missing') : ''
  if (f.type === 'number' && !/^-?(\d+(\.\d*)?|\.\d+)$/.test(value)) return t('record.number')
  if (f.type === 'date_time' && Number.isNaN(Date.parse(value))) return t('record.time')
  if (f.maxLength && [...value].length > f.maxLength) return t('record.long', { max: f.maxLength })
  return ''
}
async function save() {
  if (busy.value) return
  failure.value = ''
  problems.value = Object.fromEntries(fields.value.map((f) => [f.name, check(f)]).filter(([, p]) => p))
  if (Object.keys(problems.value).length) return focusError(`#${id}`)
  busy.value = true
  const sent = Object.fromEntries(changed.value.map((f) => [f.name, f.type === 'date_time' ? toUTC(values.value[f.name]!) : values.value[f.name]!]))
  const { data, error } = await saveRecord(props.form.name, props.record?.sys_id?.value, { ...props.given, ...sent })
  busy.value = false
  if (data) {
    open.value = false
    emit('saved', data.sys_id)
    return
  }
  problems.value = error?.fields ?? {}
  // Also what is wrong with fields that aren't here.
  const others = Object.entries(problems.value).filter(([name]) => !fields.value.some((f) => f.name === name)).map(([name, text]) => `${name}: ${text}`)
  failure.value = [error?.message ?? t('error.connection'), ...others].join(' ')
  void focusError(`#${id}`)
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="changed.length > 0" :busy="busy" :title="t(record ? 'record.edit' : 'record.new', { table: form.label })">
    <form :id="id" novalidate @submit.prevent="save">
      <component :is="part.label ? 'fieldset' : 'div'" v-for="(part, i) in parts" :key="i" class="min-w-0">
      <legend v-if="part.label" class="mb-3 w-full border-b border-hair pb-1 text-lg font-bold"><bdi>{{ part.label }}</bdi></legend>
      <FormRow>
        <FormField v-for="f in part.fields" :key="f.name" :class="{ 'col-span-full': isLong(f) }" :label="f.mandatory ? t('record.required', { field: f.label }) : f.label" :error="problems[f.name]"
          :hint="numbered(f) ? t('record.numberHint') : f.type === 'journal' ? `${t(f.internal ? 'journal.noteHint' : 'journal.commentHint')} ${t('record.journalHint')}` : undefined">
          <ValueInput v-model="values[f.name]" :field="f" :name="record?.[f.name]?.display_value" :optional="!f.mandatory" />
        </FormField>
      </FormRow>
      </component>
      <div role="alert"><p v-if="failure" class="font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
