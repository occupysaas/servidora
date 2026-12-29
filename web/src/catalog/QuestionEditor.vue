<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { findTables, nameFor } from '../admin/api'
import ChoiceLines from '../admin/ChoiceLines.vue'
import { choicesOf, linesOf } from '../admin/choices'
import { focusError } from '../app/focus'
import type { FieldType } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import type { Question } from './api'

// Adds or changes one question of an item. The list of them saves it.
const props = defineProps<{ question?: Question; /** Names that others have. */ taken: readonly string[]; /** Whether the person can look up tables. */ tables: boolean }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ done: [question: Question] }>()
const { t } = useI18n()
const id = useId()
const types = computed<FieldType[]>(() => ['text', 'number', 'date', 'date_time', 'yes_no', 'choice', ...(props.tables || props.question?.type === 'reference' ? ['reference' as const] : [])])
const begin = () => ({
  label: props.question?.label ?? '', hint: props.question?.hint ?? '', type: props.question?.type ?? 'text' as FieldType, mandatory: !!props.question?.mandatory,
  maxLength: String(props.question?.maxLength ?? 255), decimals: String(props.question?.decimals ?? 0), table: props.question?.table ?? '',
  choices: linesOf(props.question?.choices, false),
})
const form = ref(begin())
const before = ref('')
const problems = ref<Record<string, string>>({})
const dirty = computed(() => JSON.stringify(form.value) !== before.value)
watch(open, (is) => {
  if (!is) return
  form.value = begin()
  before.value = JSON.stringify(form.value)
  problems.value = {}
}, { immediate: true })

/** A name for answers. Nobody sees it, so it only has to be another one. */
function named(label: string) {
  const base = nameFor(label).slice(0, 70) || 'question'
  let name = base
  for (let i = 2; props.taken.includes(name); i++) name = `${base}_${i}`
  return name
}
function submit() {
  const { label, hint, type, mandatory, maxLength, decimals, table } = form.value
  const missing = (text: string) => (text.trim() ? '' : t('record.missing'))
  const whole = (text: string, least: number, most: number) => (/^\d+$/.test(text.trim()) && Number(text) >= least && Number(text) <= most ? '' : t('question.whole', { least, most }))
  const choices = choicesOf(form.value.choices)
  problems.value = Object.fromEntries(Object.entries({
    label: missing(label), maxLength: type === 'text' ? whole(maxLength, 1, 10_000) : '', decimals: type === 'number' ? whole(decimals, 0, 9) : '', table: type === 'reference' ? missing(table) : '',
    choices: type !== 'choice' ? '' : !choices.some((c) => c.active) || choices.some((c) => !c.label.trim() || !c.value.trim()) ? t('record.missing') : new Set(choices.map((c) => c.value.trim())).size < choices.length ? t('question.twice') : '',
  }).filter(([, text]) => text))
  if (Object.keys(problems.value).length) return void focusError(`#${id}`)
  open.value = false
  emit('done', {
    name: props.question?.name ?? named(label), label: label.trim(), type, mandatory: type !== 'yes_no' && mandatory, ...(hint.trim() ? { hint: hint.trim() } : {}),
    ...(type === 'text' ? { maxLength: Number(maxLength) } : {}), ...(type === 'number' ? { decimals: Number(decimals) } : {}), ...(type === 'reference' ? { table } : {}), ...(type === 'choice' ? { choices } : {}),
  })
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :title="t(question ? 'question.edit' : 'question.new')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('question.label')" :error="problems.label"><TextInput v-model="form.label" dir="auto" maxlength="200" autocomplete="off" /></FormField>
      <FormField :label="t('question.hint')" :hint="t('question.hintHint')"><TextInput v-model="form.hint" dir="auto" maxlength="500" autocomplete="off" /></FormField>
      <FormRow>
        <FormField :label="t('question.type')"><SelectInput :model-value="form.type" :options="types.map((type) => ({ value: type, label: t(`type.${type}`) }))" @update:model-value="form.type = $event as FieldType" /></FormField>
        <FormField v-if="form.type === 'text'" :label="t('field.length')" :hint="t('field.longHint')" :error="problems.maxLength"><TextInput v-model="form.maxLength" inputmode="numeric" autocomplete="off" /></FormField>
        <FormField v-else-if="form.type === 'number'" :label="t('field.decimals')" :error="problems.decimals"><TextInput v-model="form.decimals" inputmode="numeric" autocomplete="off" /></FormField>
        <FormField v-else-if="form.type === 'reference'" :label="t('field.target')" :hint="t('question.targetHint')" :error="problems.table">
          <SearchInput v-if="tables" v-model="form.table" :options="form.table ? [{ value: form.table, label: form.table }] : []" :search="findTables" />
          <TextInput v-else v-model="form.table" readonly />
        </FormField>
      </FormRow>
      <ChoiceLines v-if="form.type === 'choice'" :hint="t('question.choicesHint')" v-model="form.choices" :error="problems.choices" />
      <CheckBox v-if="form.type !== 'yes_no'" v-model="form.mandatory" :label="t('question.mandatory')" />
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary">{{ t('filter.apply') }}</AppButton>
    </template>
  </AppDialog>
</template>
