<script setup lang="ts">
import { nextTick, onMounted, useId } from 'vue'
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
defineProps<{ error?: string; hint?: string }>()
const most = 200 // the server's limit
const lines = defineModel<Line[]>({ required: true })
const { t } = useI18n()
const id = useId()
onMounted(() => { if (!lines.value.length) lines.value.push(newLine()) })
function rename(line: Line, label: string) {
  line.label = label
  if (!line.valued) line.value = nameFor(label) || label.trim()
}
function move(from: number, to: number) {
  const [line] = lines.value.splice(from, 1)
  lines.value.splice(to, 0, line!)
  void focus(to, to < from ? 'up' : 'down', to < from ? 'down' : 'up')
}
function remove(i: number) {
  lines.value.splice(i, 1)
  void focus(Math.min(i, lines.value.length - 1), 'remove')
}
/** The button that was used is gone or somewhere else. */
async function focus(line: number, ...parts: string[]) {
  await nextTick()
  const row = document.querySelectorAll(`#${CSS.escape(id)} [data-line]`)[line]
  const next = parts.map((part) => row?.querySelector<HTMLElement>(`[data-part="${part}"]:not(:disabled)`)).find((button) => button)
  ;(next ?? document.querySelector<HTMLElement>(`#${CSS.escape(id)} [data-add]`))?.focus()
}
</script>

<template>
  <fieldset :id="id" class="mb-4 min-w-0">
    <legend class="mb-2 font-bold">{{ t('field.choices') }}</legend>
    <p class="mb-2 text-sm text-muted">{{ hint ?? t('field.choicesHint') }}</p>
    <FormRow v-for="(line, i) in lines" :key="line.key" data-line class="sm:grid-cols-[1fr_1fr_auto]!">
      <FormField :label="t('field.choiceLabel', { number: i + 1 })"><TextInput :model-value="line.label" dir="auto" maxlength="100" autocomplete="off" @update:model-value="rename(line, $event)" /></FormField>
      <FormField :label="t('field.choiceValue', { number: i + 1 })"><TextInput v-model="line.value" dir="auto" maxlength="100" autocomplete="off" :readonly="line.old" @input="line.valued = true" /></FormField>
      <FormActions>
        <IconButton icon="up" data-part="up" :label="t('order.up', { name: line.label })" :disabled="i === 0" @click="move(i, i - 1)" />
        <IconButton icon="down" data-part="down" :label="t('order.down', { name: line.label })" :disabled="i === lines.length - 1" @click="move(i, i + 1)" />
        <IconButton v-if="line.old || !line.active" icon="check" :label="t('field.choiceActive', { name: line.label })" :aria-pressed="line.active" @click="line.active = !line.active" />
        <IconButton v-if="!line.old" icon="trash" data-part="remove" :label="t('field.choiceRemove', { number: i + 1 })" @click="remove(i)" />
      </FormActions>
    </FormRow>
    <AppButton data-add :disabled="lines.length >= most" @click="lines.push(newLine())">{{ t('field.choiceAdd') }}</AppButton>
    <div role="alert"><p v-if="error" class="mt-2 font-bold text-accent">{{ error }}</p></div>
  </fieldset>
</template>
