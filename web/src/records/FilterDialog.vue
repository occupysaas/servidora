<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import IconButton from '../ui/IconButton.vue'
import SelectInput from '../ui/SelectInput.vue'
import type { Field } from './api'
import { toLocal, toUTC } from './fields'
import { hasValue, read, testsFor, write, type Condition, type Test } from './query'
import ValueInput from './ValueInput.vue'

const props = defineProps<{ fields: readonly Field[]; filter: string }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ apply: [filter: string] }>()
const { t } = useI18n()
// Several of these dialogs can be on a page, and each button names its form.
const id = useId()
const usable = computed(() => props.fields.filter((f) => f.type !== 'journal'))
const field = (name: string) => usable.value.find((f) => f.name === name)!
/** `was` is a time as it came, which can be more exact than what the input shows. */
type Line = Condition & { key: number; was?: { utc: string; local: string } }
const lines = ref<Line[]>([])
/** The filter does more than this dialog can show. */
const complex = ref(false)
const tried = ref(false)
let next = 0

watch(open, (is) => {
  if (!is) return
  const conditions = read(props.filter, usable.value)
  tried.value = false
  complex.value = !conditions
  lines.value = (conditions ?? []).map((c) => {
    if (field(c.field).type !== 'date_time') return { ...c, key: next++ }
    const local = toLocal(c.value)
    return { ...c, key: next++, value: local, was: { utc: c.value, local } }
  })
  if (!lines.value.length && !complex.value) add()
}, { immediate: true })

const fresh = (f: Field) => ({ field: f.name, test: testsFor(f)[0]!, value: f.type === 'yes_no' ? 'true' : '' })
function add() {
  complex.value = false
  const first = usable.value[0]
  if (first) lines.value.push({ key: next++, ...fresh(first) })
}
const choose = (line: Line, name: string) => Object.assign(line, { was: undefined }, fresh(field(name)))
const isTime = (line: Line) => field(line.field).type === 'date_time'
function wrong(line: Line) {
  if (!hasValue(line.test)) return ''
  if (!line.value.trim() || (isTime(line) && !toUTC(line.value))) return t('record.missing')
  return line.value.includes('^') ? t('filter.caret') : ''
}
function stored(line: Line) {
  if (!isTime(line)) return line.value.trim()
  return line.was?.local === line.value ? line.was.utc : toUTC(line.value)
}
function apply() {
  tried.value = true
  if (lines.value.some(wrong)) return focusError(`#${id}`)
  open.value = false
  emit('apply', write(lines.value.map((c) => ({ ...c, value: stored(c) }))))
}
</script>

<template>
  <AppDialog v-model:open="open" wide :title="t('filter.title')">
    <form :id="id" novalidate @submit.prevent="apply">
      <p v-if="complex" class="mb-4">{{ t('filter.complex') }}</p>
      <p v-else-if="!lines.length" class="mb-4 text-muted">{{ t('filter.none') }}</p>
      <p v-else-if="lines.length > 1" class="mb-4 text-muted">{{ t('filter.all') }}</p>
      <FormRow v-for="(line, i) in lines" :key="line.key" class="sm:grid-cols-[1fr_1fr_1fr_auto]!">
        <FormField :label="t('filter.field')">
          <SelectInput :model-value="line.field" :options="usable.map((f) => ({ value: f.name, label: f.label }))" @update:model-value="choose(line, $event)" />
        </FormField>
        <FormField :label="t('filter.test')">
          <SelectInput :model-value="line.test" @update:model-value="line.test = $event as Test" :options="testsFor(field(line.field)).map((test) => ({ value: test, label: t(`test.${test}`) }))" />
        </FormField>
        <FormField v-if="hasValue(line.test)" :label="t('filter.value')" :error="tried ? wrong(line) : ''">
          <ValueInput :key="line.field" v-model="line.value" :field="field(line.field)" short />
        </FormField>
        <span v-else class="max-sm:hidden" />
        <FormActions><IconButton icon="trash" :label="t('filter.remove', { number: i + 1 })" @click="lines.splice(i, 1)" /></FormActions>
      </FormRow>
      <AppButton @click="add">{{ t(complex ? 'filter.replace' : 'filter.add') }}</AppButton>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton v-if="!complex" type="submit" :form="id" variant="primary">{{ t('filter.apply') }}</AppButton>
    </template>
  </AppDialog>
</template>
