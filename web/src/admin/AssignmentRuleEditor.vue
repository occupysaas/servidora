<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Field } from '../records/api'
import FilterDialog from '../records/FilterDialog.vue'
import RecordInput from '../records/RecordInput.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import TextInput from '../ui/TextInput.vue'
import { setAssignmentRules, type AssignmentRule, type AssignmentRules, type Table } from './api'
import { useCondition } from './condition'
import { useSave } from './useSave'

// Adds an assignment rule, or changes or deletes the one at `at`.
const props = defineProps<{ table: Table; rules: AssignmentRule[]; names: Record<string, string>; at?: number; fields: readonly Field[] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [rules: AssignmentRules]; stale: [message: string] }>()
const { t } = useI18n()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['name', 'group', 'person', 'condition'])
const { describe } = useCondition(() => props.fields)
const blank = { name: '', condition: '', group: '', person: '', active: true }
const rule = ref({ ...blank })
const before = ref({ ...blank })
const filtering = ref(false)
const dirty = computed(() => JSON.stringify(rule.value) !== JSON.stringify(before.value))
watch(open, (is) => {
  if (!is) return
  reset()
  before.value = { ...blank, ...(props.at === undefined ? {} : props.rules[props.at]) }
  rule.value = { ...before.value }
}, { immediate: true })

async function send(rules: AssignmentRule[], wrong: Record<string, string>) {
  const at = props.at ?? props.rules.length
  const done = await save(wrong, async () => {
    const reply = await setAssignmentRules(props.table.name, rules, props.rules)
    if (reply.status === 409) emit('stale', reply.error?.message ?? '')
    const start = `rules.${at}.`
    if (reply.error?.fields) reply.error.fields = Object.fromEntries(Object.entries(reply.error.fields).map(([name, text]) => [name.startsWith(start) ? name.slice(start.length) : name, text]))
    return reply
  })
  if (!done) return
  open.value = false
  emit('saved', done)
}
function submit() {
  const { name, condition, group, person, active } = rule.value
  const next: AssignmentRule = { name: name.trim(), active, ...(condition && { condition }), ...(group && { group }), ...(person && { person }) }
  const rules = [...props.rules]
  rules.splice(props.at ?? rules.length, 1, next)
  void send(rules, { name: next.name ? '' : t('record.missing'), group: group || person ? '' : t('assign.missing') })
}
const remove = () => void send(props.rules.filter((_, i) => i !== props.at), {})
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t(at === undefined ? 'assign.add' : 'assign.edit')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('assign.name')" :error="problems.name"><TextInput v-model="rule.name" maxlength="100" autocomplete="off" /></FormField>
      <div class="mb-4">
        <p class="font-bold">{{ t('rule.condition') }}</p>
        <p class="mb-2 wrap-anywhere"><bdi>{{ rule.condition ? describe(rule.condition) : t('assign.always') }}</bdi></p>
        <AppButton @click="filtering = true">{{ t('rule.setCondition') }}</AppButton>
        <div role="alert"><p v-if="problems.condition" class="mt-1 font-bold text-accent">{{ problems.condition }}</p></div>
      </div>
      <FormField :label="t('assign.group')" :error="problems.group"><RecordInput v-model="rule.group" table="sys_user_group" :name="names[rule.group]" clearable /></FormField>
      <FormField :label="t('assign.person')" :hint="t('assign.personHint')" :error="problems.person"><RecordInput v-model="rule.person" table="sys_user" :name="names[rule.person]" clearable /></FormField>
      <CheckBox v-model="rule.active" :label="t('assign.active')" />
      <div role="alert"><p v-if="failure" class="font-bold text-accent">{{ failure }}</p></div>
    </form>
    <FilterDialog v-model:open="filtering" :fields="fields" :filter="rule.condition" @apply="rule.condition = $event" />
    <template #footer="{ close }">
      <AppButton v-if="at !== undefined" class="me-auto" variant="danger" :disabled="busy" @click="remove">{{ t('action.delete') }}</AppButton>
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
