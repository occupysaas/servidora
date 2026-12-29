<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { findTables } from '../admin/api'
import { useCondition } from '../admin/condition'
import { useSave } from '../admin/useSave'
import { getForm, type Field } from '../records/api'
import { useFields } from '../records/fields'
import FilterDialog from '../records/FilterDialog.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import SearchInput from '../ui/SearchInput.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { createFlow, updateFlow, type Flow, type TriggerEvent } from './api'

// Creates a flow or edits its metadata and trigger settings.
const props = defineProps<{ flow?: Flow }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [flow: Flow]; stale: [] }>()
const { t } = useI18n()
const { standard } = useFields()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['name', 'description', 'table', 'triggerEvent', 'triggerCondition'])

const name = ref('')
const description = ref('')
const table = ref('')
const triggerEvent = ref<TriggerEvent>('create')
const triggerCondition = ref('')
const active = ref(true)
const filtering = ref(false)
const tableFields = ref<Field[]>([])

const conditionFields = computed(() => [...tableFields.value, ...standard.value])
const { describe } = useCondition(() => conditionFields.value)

let fieldReq = 0
async function loadFields(tableName: string) {
  const req = ++fieldReq
  if (!tableName) {
    tableFields.value = []
    return
  }
  const { data } = await getForm(tableName)
  if (req !== fieldReq) return
  tableFields.value = data?.fields ?? []
}

const dirty = computed(() => {
  if (props.flow) {
    return (
      name.value !== props.flow.name ||
      description.value !== (props.flow.description ?? '') ||
      triggerEvent.value !== props.flow.triggerEvent ||
      triggerCondition.value !== (props.flow.triggerCondition ?? '') ||
      active.value !== props.flow.active
    )
  }
  return !!(name.value || description.value || table.value || triggerCondition.value || triggerEvent.value !== 'create' || !active.value)
})

watch(open, (is) => {
  if (!is) return
  reset()
  name.value = props.flow?.name ?? ''
  description.value = props.flow?.description ?? ''
  table.value = props.flow?.table ?? ''
  triggerEvent.value = props.flow?.triggerEvent ?? 'create'
  triggerCondition.value = props.flow?.triggerCondition ?? ''
  active.value = props.flow?.active ?? true
  void loadFields(table.value)
}, { immediate: true })

watch(table, (now, was) => {
  if (!open.value || now === was) return
  if (!props.flow) triggerCondition.value = ''
  void loadFields(now)
})

const triggerOptions = computed(() => [
  { value: 'create', label: t('flow.trigger.create') },
  { value: 'update', label: t('flow.trigger.update') },
  { value: 'both', label: t('flow.trigger.both') },
])

async function submit() {
  const local: Record<string, string> = {
    name: !name.value.trim() ? t('record.missing') : '',
    table: !table.value ? t('record.missing') : '',
  }
  const done = await save(local, async () => {
    const payload = {
      name: name.value.trim(),
      description: description.value.trim(),
      table: table.value,
      triggerEvent: triggerEvent.value,
      triggerCondition: triggerCondition.value,
      steps: props.flow?.steps ?? [],
      active: active.value,
      ...(props.flow ? { revision: props.flow.revision } : {}),
    }
    const reply = props.flow ? await updateFlow(props.flow.id, payload) : await createFlow(payload)
    if (reply.status === 409) emit('stale')
    return reply
  })
  if (!done) return
  open.value = false
  emit('saved', done)
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t(flow ? 'flow.edit' : 'flow.new')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('flow.name')" :error="problems.name">
        <TextInput v-model="name" dir="auto" autocomplete="off" />
      </FormField>
      <FormField :label="t('flow.description')" :error="problems.description">
        <TextArea v-model="description" dir="auto" />
      </FormField>
      <FormField v-if="!flow" :label="t('flow.table')" :error="problems.table">
        <SearchInput v-model="table" :search="findTables" />
      </FormField>
      <FormField :label="t('flow.triggerLabel')" :error="problems.triggerEvent">
        <SelectInput :model-value="triggerEvent" :options="triggerOptions" @update:model-value="triggerEvent = $event as TriggerEvent" />
      </FormField>
      <div v-if="table && tableFields.length" class="mb-4">
        <p class="font-bold">{{ t('flow.triggerCondition') }}</p>
        <p class="mb-2 wrap-anywhere text-muted"><bdi>{{ triggerCondition ? describe(triggerCondition) : t('rule.always') }}</bdi></p>
        <div class="flex flex-wrap gap-2">
          <AppButton @click="filtering = true">{{ t('rule.setCondition') }}</AppButton>
          <AppButton v-if="triggerCondition" @click="triggerCondition = ''">{{ t('flow.clearCondition') }}</AppButton>
        </div>
        <p v-if="problems.triggerCondition" class="mt-1 font-bold text-accent">{{ problems.triggerCondition }}</p>
      </div>
      <CheckBox v-model="active" :label="t('flow.active')" :hint="t('flow.activeHint')" />
      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    </form>
    <FilterDialog v-model:open="filtering" :fields="conditionFields" :filter="triggerCondition" @apply="triggerCondition = $event" />
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
