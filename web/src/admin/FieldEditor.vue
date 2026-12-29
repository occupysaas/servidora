<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { FieldType } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import IconButton from '../ui/IconButton.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import { addField, changeField, findTables, nameFor, type Own, type Table } from './api'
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
interface Line { key: number; value: string; label: string; active: boolean; old: boolean; valued: boolean }
const start = () => ({
  label: props.field?.label ?? '', name: props.field?.name ?? '', type: props.field?.type ?? 'text' as FieldType, mandatory: !!props.field?.mandatory, hidden: !!props.field?.hidden,
  maxLength: String(props.field?.maxLength ?? 255), decimals: String(props.field?.decimals ?? 0), target: '',
  choices: (props.field?.choices ?? []).map((c): Line => ({ ...c, key: next++, old: true, valued: true })),
})
let next = 0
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
watch(() => form.value.type, (type) => { if (type === 'choice' && !form.value.choices.length) addChoice() })

const addChoice = () => form.value.choices.push({ key: next++, value: '', label: '', active: true, old: false, valued: false })
function rename(line: Line, label: string) {
  line.label = label
  if (!line.valued) line.value = nameFor(label) || label.trim()
}
function move(from: number, to: number) {
  const [line] = form.value.choices.splice(from, 1)
  form.value.choices.splice(to, 0, line!)
}

async function submit() {
  const { label, name, type, mandatory, hidden, maxLength, decimals, target } = form.value
  const missing = (text: string) => (text.trim() ? '' : t('record.missing'))
  const whole = (text: string) => (/^\d{1,6}$/.test(text.trim()) ? '' : t('field.whole'))
  const choices = form.value.choices.filter((c) => c.old || c.label.trim() || c.value.trim()).map((c) => ({ value: c.value, label: c.label, active: c.active }))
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
      <fieldset v-if="form.type === 'choice'" class="mb-4 min-w-0">
        <legend class="mb-2 font-bold">{{ t('field.choices') }}</legend>
        <p class="mb-2 text-sm text-muted">{{ t('field.choicesHint') }}</p>
        <FormRow v-for="(line, i) in form.choices" :key="line.key" class="sm:grid-cols-[1fr_1fr_auto]!">
          <FormField :label="t('field.choiceLabel', { number: i + 1 })"><TextInput :model-value="line.label" dir="auto" maxlength="100" autocomplete="off" @update:model-value="rename(line, $event)" /></FormField>
          <FormField :label="t('field.choiceValue', { number: i + 1 })"><TextInput v-model="line.value" dir="auto" maxlength="100" autocomplete="off" :readonly="line.old" @input="line.valued = true" /></FormField>
          <FormActions>
            <IconButton icon="up" :label="t('order.up', { name: line.label })" :disabled="i === 0" @click="move(i, i - 1)" />
            <IconButton icon="down" :label="t('order.down', { name: line.label })" :disabled="i === form.choices.length - 1" @click="move(i, i + 1)" />
            <IconButton v-if="line.old" icon="check" :label="t('field.choiceActive', { name: line.label })" :aria-pressed="line.active" @click="line.active = !line.active" />
            <IconButton v-else icon="trash" :label="t('field.choiceRemove', { number: i + 1 })" @click="form.choices.splice(i, 1)" />
          </FormActions>
        </FormRow>
        <AppButton @click="addChoice">{{ t('field.choiceAdd') }}</AppButton>
        <div role="alert"><p v-if="problems.choices" class="mt-2 font-bold text-accent">{{ problems.choices }}</p></div>
      </fieldset>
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
