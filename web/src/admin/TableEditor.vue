<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import TextInput from '../ui/TextInput.vue'
import { changeTable, createTable, findTables, nameFor, type Table } from './api'
import { useSave } from './useSave'

// Adds a table, or changes `table`.
const props = defineProps<{ table?: Table }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [table: Table] }>()
const { t } = useI18n()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['label', 'name', 'extends', 'numberPrefix'])
const label = ref('')
const name = ref('')
const named = ref(false) // someone typed a name, so it no longer follows the label
const above = ref('')
const prefix = ref('')
const hidden = ref(false)
const dirty = computed(() => (props.table ? label.value !== props.table.label || hidden.value !== !!props.table.hidden : !!(label.value || name.value || above.value || prefix.value)))
watch(open, (is) => {
  if (!is) return
  reset()
  label.value = props.table?.label ?? ''
  hidden.value = !!props.table?.hidden
  name.value = above.value = prefix.value = ''
  named.value = false
}, { immediate: true })
watch(label, (text) => { if (!named.value) name.value = nameFor(text) })

async function submit() {
  const missing = (text: string) => (text.trim() ? '' : t('record.missing'))
  const number = prefix.value.trim().toUpperCase()
  const done = props.table
    ? await save({ label: missing(label.value) }, () => changeTable(props.table!.name, { label: label.value, hidden: hidden.value }))
    : await save({ label: missing(label.value), name: missing(name.value) }, () => createTable({
      name: name.value.trim(), label: label.value, extends: above.value || undefined, numberPrefix: number || undefined,
      // What a list and a link call a record. A table that extends another has it from there.
      fields: above.value ? [] : [
        ...(number ? [{ name: 'number', label: t('table.number'), type: 'text' as const, maxLength: 40 }] : []),
        { name: 'name', label: t('table.nameField'), type: 'text' as const, mandatory: true },
      ],
    }))
  if (!done) return
  open.value = false
  emit('saved', done)
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t(table ? 'table.edit' : 'table.new')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('table.label')" :error="problems.label"><TextInput v-model="label" dir="auto" maxlength="100" autocomplete="off" /></FormField>
      <template v-if="!table">
        <FormField :label="t('table.name')" :hint="t('table.nameHint')" :error="problems.name"><TextInput v-model="name" dir="ltr" maxlength="80" autocomplete="off" spellcheck="false" @input="named = true" /></FormField>
        <FormField :label="t('table.extends')" :hint="t('table.extendsHint')" :error="problems.extends"><SearchInput v-model="above" :search="findTables" clearable /></FormField>
        <FormField :label="t('table.prefix')" :hint="t('table.prefixHint')" :error="problems.numberPrefix"><TextInput v-model="prefix" dir="ltr" maxlength="10" autocomplete="off" /></FormField>
      </template>
      <CheckBox v-else v-model="hidden" :label="t('table.hidden')" :hint="t('table.hiddenHint')" />
      <div role="alert"><p v-if="failure" class="font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
