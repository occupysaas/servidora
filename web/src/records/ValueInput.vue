<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import DateTimeInput from '../ui/DateTimeInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import type { Field } from './api'
import { isLong } from './fields'
import RecordInput from './RecordInput.vue'

// The control for a field's type. The model is text: a time is where the person
// is, and a record is its ID.
const props = defineProps<{ field: Field; /** The name of a chosen record. */ name?: string; /** Also offers no value. */ optional?: boolean; /** One line, whatever the length. */ short?: boolean }>()
const model = defineModel<string>({ default: '' })
const { t } = useI18n()
const options = computed(() => {
  const none = props.optional || !model.value ? [{ value: '', label: '–' }] : []
  if (props.field.type === 'yes_no') return [...(model.value ? [] : none), { value: 'true', label: t('value.yes') }, { value: 'false', label: t('value.no') }]
  // One that isn't offered any more stays while a record has it.
  return [...none, ...(props.field.choices ?? []).filter((c) => c.active || c.value === model.value)]
})
</script>

<template>
  <SelectInput v-if="field.type === 'choice' || field.type === 'yes_no'" v-model="model" :options="options" />
  <RecordInput v-else-if="field.type === 'reference'" v-model="model" :table="field.table!" :name="name" :clearable="optional" />
  <TextInput v-else-if="field.type === 'date'" v-model="model" type="date" max="9999-12-31" />
  <DateTimeInput v-else-if="field.type === 'date_time'" v-model="model" />
  <TextInput v-else-if="field.type === 'number'" v-model="model" inputmode="decimal" autocomplete="off" />
  <TextArea v-else-if="isLong(field) && !short" v-model="model" />
  <TextInput v-else v-model="model" dir="auto" autocomplete="off" />
</template>
