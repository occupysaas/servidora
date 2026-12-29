<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { isLong } from '../records/fields'
import ValueInput from '../records/ValueInput.vue'
import FormField from '../ui/FormField.vue'
import type { Question } from './api'
import type { Answers } from './answers'

// The questions of an item with an input for each.
defineProps<{ questions: readonly Question[]; problems?: Record<string, string> }>()
const answers = defineModel<Answers>({ required: true })
const { t } = useI18n()
</script>

<template>
  <FormField v-for="q in questions" :key="`${q.name} ${q.type} ${q.table}`" :class="{ 'max-w-md': !isLong(q) && q.type !== 'text' }" :label="q.mandatory ? t('record.required', { field: q.label }) : q.label" :hint="q.hint" :error="problems?.[q.name]">
    <ValueInput v-model="answers[q.name]" :field="q" :optional="!q.mandatory" />
  </FormField>
</template>
