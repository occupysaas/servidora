<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FieldType } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import { addField, changeField, findTables, nameFor, type Own, type Table } from './api'
import ChoiceLines from './ChoiceLines.vue'
import { choicesOf, linesOf } from './choices'
import { useSave } from './useSave'

// Adds a field to a table, or changes `field`. What records and programs rely
// on, such as the type, can't change.
const props = defineProps<{ table: Table; field?: Own }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [table: Table] }>()
const { t } = useI18n()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['label', 'name', 'type', 'maxLength', 'decimals', 'table', 'choices', 'hidden'])

const types: FieldType[] = ['text', 'number', 'date', 'date_time', 'yes_no', 'choice', 'reference', 'journal']
const start = () => ({
  label: props.field?.label ?? '', name: props.field?.name ?? '', type: props.field?.type ?? 'text' as FieldType, mandatory: !!props.field?.mandatory, hidden: !!props.field?.hidden,
  maxLength: String(props.field?.maxLength ?? 255), decimals: String(props.field?.decimals ?? 0), target: '',
  choices: linesOf(props.field?.choices, true),
})
const form = ref(start())
const named = ref(false)
const before = ref('')
const dirty = computed(() => JSON.stringify(form.value) !== before.value)
watch(open, (is) => {
  if (!is) return
  reset()
  form.value = start()
  before.value = JSON.stringify(form.value)
  named.value = false
}, { immediate: true })
watch(() => form.value.label, (text) => { if (!props.field && !named.value) form.value.name = nameFor(text) })

async function submit() {
  const { label, name, type, mandatory, hidden, maxLength, decimals, target } = form.value
  const missing = (text: string) => (text.trim() ? '' : t('record.missing'))
  const whole = (text: string) => (/^\d{1,6}$/.test(text.trim()) ? '' : t('field.whole'))
  const choices = choicesOf(form.value.choices)
  const wrong = {
    label: missing(label), name: missing(name), maxLength: type === 'text' ? whole(maxLength) : '', decimals: type === 'number' ? whole(decimals) : '',
    table: type === 'reference' && !props.field ? missing(target) : '', choices: type === 'choice' && !choices.length ? t('record.missing') : '',
  }
  const needed = type !== 'yes_no' && mandatory
  const done = await save(wrong, () => {
    const special = { ...(type === 'text' ? { maxLength: Number(maxLength) } : {}), ...(type === 'choice' ? { choices } : {}) }
    if (props.field) return changeField(props.table.name, props.field.name, { label, mandatory: needed, hidden, ...special })
    return addField(props.table.name, { name: name.trim(), label, type, mandatory: needed, ...special, ...(type === 'number' ? { decimals: Number(decimals) } : {}), ...(type === 'reference' ? { table: target } : {}) })
  })
  if (!done) return
  open.value = false
  emit('saved', done)
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="t(field ? 'field.edit' : 'field.new')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormRow>
        <FormField :label="t('field.label')" :error="problems.label"><TextInput v-model="form.label" dir="auto" maxlength="100" autocomplete="off" /></FormField>
        <FormField v-if="!field" :label="t('table.name')" :hint="t('table.nameHint')" :error="problems.name"><TextInput v-model="form.name" dir="ltr" maxlength="80" autocomplete="off" spellcheck="false" @input="named = true" /></FormField>
      </FormRow>
      <FormRow>
        <FormField v-if="!field" :label="t('field.type')" :hint="t('field.typeHint')" :error="problems.type"><SelectInput :model-value="form.type" @update:model-value="form.type = $event as FieldType" :options="types.map((type) => ({ value: type, label: t(`type.${type}`) }))" /></FormField>
        <FormField v-if="form.type === 'text'" :label="t('field.length')" :hint="field ? t('field.lengthHint') : t('field.longHint')" :error="problems.maxLength"><TextInput v-model="form.maxLength" inputmode="numeric" autocomplete="off" /></FormField>
        <FormField v-else-if="form.type === 'number' && !field" :label="t('field.decimals')" :error="problems.decimals"><TextInput v-model="form.decimals" inputmode="numeric" autocomplete="off" /></FormField>
        <FormField v-else-if="form.type === 'reference' && !field" :label="t('field.target')" :error="problems.table"><SearchInput v-model="form.target" :search="findTables" /></FormField>
      </FormRow>
      <ChoiceLines v-if="form.type === 'choice'" v-model="form.choices" :error="problems.choices" />
      <CheckBox v-if="form.type !== 'yes_no'" v-model="form.mandatory" :label="t('field.mandatory')" :disabled="form.hidden" />
      <CheckBox v-if="field" v-model="form.hidden" :label="t('field.hidden')" :hint="t('field.hiddenHint')" :disabled="form.mandatory && form.type !== 'yes_no'" />
      <div role="alert"><p v-if="failure || problems.hidden" class="font-bold text-accent">{{ failure || problems.hidden }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
