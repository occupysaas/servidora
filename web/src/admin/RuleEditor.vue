<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Field } from '../records/api'
import FilterDialog from '../records/FilterDialog.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import { findRoles, setRules, type Action, type Rule, type Table } from './api'
import { useCondition } from './condition'
import { useSave } from './useSave'

// Adds an access rule to those that the table has.
const props = defineProps<{ table: Table; rules: Rule[]; /** Those of the tables above too, for conditions. */ fields: readonly Field[] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [rules: Rule[]]; stale: [] }>()
const { t } = useI18n()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['action', 'field', 'role', 'condition'])
const { describe } = useCondition(() => props.fields)
const action = ref<Action>('read')
const field = ref('')
const everyone = ref('role')
const role = ref('')
const condition = ref('')
const filtering = ref(false)
const actions = computed<Action[]>(() => (field.value ? ['read', 'write'] : ['read', 'create', 'write', 'delete']))
const dirty = computed(() => action.value !== 'read' || !!field.value || !!role.value || !!condition.value || everyone.value !== 'role')
watch(open, (is) => {
  if (!is) return
  reset()
  action.value = 'read'
  everyone.value = 'role'
  field.value = role.value = condition.value = ''
}, { immediate: true })
watch(field, () => {
  if (!actions.value.includes(action.value)) action.value = 'read'
})

async function submit() {
  const rule: Rule = { action: action.value }
  if (field.value) rule.field = field.value
  if (everyone.value === 'role') rule.role = role.value
  if (condition.value && !field.value) rule.condition = condition.value
  const done = await save({ role: everyone.value === 'role' && !role.value ? t('record.missing') : '' }, async () => {
    const reply = await setRules(props.table.name, [...props.rules, rule], props.rules)
    if (reply.status === 409) emit('stale')
    // The new rule is the last one, and its messages belong to this form.
    const start = `rules.${props.rules.length}.`
    if (reply.error?.fields) reply.error.fields = Object.fromEntries(Object.entries(reply.error.fields).map(([name, text]) => [name.startsWith(start) ? name.slice(start.length) : name, text]))
    return reply
  })
  if (!done) return
  open.value = false
  emit('saved', done.rules)
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t('rule.new')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('rule.who')"><SelectInput v-model="everyone" :options="[{ value: 'role', label: t('rule.withRole') }, { value: 'all', label: t('rule.everyone') }]" /></FormField>
      <FormField v-if="everyone === 'role'" :label="t('rule.role')" :error="problems.role"><SearchInput v-model="role" :search="findRoles" /></FormField>
      <FormField :label="t('rule.about')" :hint="field ? t('rule.fieldHint') : undefined" :error="problems.field"><SelectInput v-model="field" :options="[{ value: '', label: t('rule.records') }, ...table.fields.map((f) => ({ value: f.name, label: f.label }))]" /></FormField>
      <FormField :label="t('rule.action')" :error="problems.action"><SelectInput :model-value="action" :options="actions.map((a) => ({ value: a, label: t(`rule.${a}`) }))" @update:model-value="action = $event as Action" /></FormField>
      <div v-if="!field" class="mb-4">
        <p class="font-bold">{{ t('rule.condition') }}</p>
        <p class="mb-2 wrap-anywhere"><bdi>{{ condition ? describe(condition) : t('rule.always') }}</bdi></p>
        <AppButton @click="filtering = true">{{ t('rule.setCondition') }}</AppButton>
      </div>
      <div role="alert"><p v-if="failure || problems.condition" class="font-bold text-accent">{{ failure || problems.condition }}</p></div>
    </form>
    <FilterDialog v-model:open="filtering" :fields="fields" :filter="condition" @apply="condition = $event" />
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
