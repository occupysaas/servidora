<script setup lang="ts">
import { onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import IconButton from '../ui/IconButton.vue'
import TextInput from '../ui/TextInput.vue'
import { nameFor } from './api'
import { newLine, type Line } from './choices'

// The choices of a field or a question, in order.
defineProps<{ error?: string }>()
const lines = defineModel<Line[]>({ required: true })
const { t } = useI18n()
onMounted(() => { if (!lines.value.length) lines.value.push(newLine()) })
function rename(line: Line, label: string) {
  line.label = label
  if (!line.valued) line.value = nameFor(label) || label.trim()
}
function move(from: number, to: number) {
  const [line] = lines.value.splice(from, 1)
  lines.value.splice(to, 0, line!)
}
</script>

<template>
  <fieldset class="mb-4 min-w-0">
    <legend class="mb-2 font-bold">{{ t('field.choices') }}</legend>
    <p class="mb-2 text-sm text-muted">{{ t('field.choicesHint') }}</p>
    <FormRow v-for="(line, i) in lines" :key="line.key" class="sm:grid-cols-[1fr_1fr_auto]!">
      <FormField :label="t('field.choiceLabel', { number: i + 1 })"><TextInput :model-value="line.label" dir="auto" maxlength="100" autocomplete="off" @update:model-value="rename(line, $event)" /></FormField>
      <FormField :label="t('field.choiceValue', { number: i + 1 })"><TextInput v-model="line.value" dir="auto" maxlength="100" autocomplete="off" :readonly="line.old" @input="line.valued = true" /></FormField>
      <FormActions>
        <IconButton icon="up" :label="t('order.up', { name: line.label })" :disabled="i === 0" @click="move(i, i - 1)" />
        <IconButton icon="down" :label="t('order.down', { name: line.label })" :disabled="i === lines.length - 1" @click="move(i, i + 1)" />
        <IconButton v-if="line.old" icon="check" :label="t('field.choiceActive', { name: line.label })" :aria-pressed="line.active" @click="line.active = !line.active" />
        <IconButton v-else icon="trash" :label="t('field.choiceRemove', { number: i + 1 })" @click="lines.splice(i, 1)" />
      </FormActions>
    </FormRow>
    <AppButton @click="lines.push(newLine())">{{ t('field.choiceAdd') }}</AppButton>
    <div role="alert"><p v-if="error" class="mt-2 font-bold text-accent">{{ error }}</p></div>
  </fieldset>
</template>
