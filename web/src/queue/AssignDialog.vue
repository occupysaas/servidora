<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import type { Row } from '../records/api'
import RecordInput from '../records/RecordInput.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import { assign } from './queue'

// Gives a task to another group or person.
const props = defineProps<{ row?: Row }>()
const emit = defineEmits<{ close: []; saved: []; taken: [by: string]; gone: [] }>()
const { t } = useI18n()
const id = useId()
const open = computed({ get: () => !!props.row, set: (is) => { if (!is) emit('close') } })
const at = (field: string) => props.row?.[field]?.value ?? ''
const group = ref('')
const person = ref('')
const busy = ref(false)
const failure = ref('')
const changed = computed(() => ({
  ...(group.value !== at('assignment_group') && { assignment_group: group.value }),
  ...(person.value !== at('assigned_to') && { assigned_to: person.value }),
}))
const dirty = computed(() => Object.keys(changed.value).length > 0)
watch(() => props.row, () => {
  group.value = at('assignment_group')
  person.value = at('assigned_to')
  failure.value = ''
}, { immediate: true })
async function save() {
  if (busy.value || !props.row) return
  if (!dirty.value) return emit('close')
  busy.value = true
  failure.value = ''
  const { done, taken, gone, error } = await assign(at('sys_class_name'), at('sys_id'), at('assigned_to'), changed.value)
  busy.value = false
  if (taken) return emit('taken', taken)
  if (gone) return emit('gone')
  if (done) return emit('saved')
  failure.value = [error?.message ?? t('error.connection'), ...Object.values(error?.fields ?? {})].join(' ')
  void focusError(`#${id}`)
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t('queue.give')">
    <form :id="id" novalidate @submit.prevent="save">
      <p class="mb-4 wrap-anywhere"><bdi>{{ at('number') }}</bdi> <bdi class="font-bold">{{ at('short_description') }}</bdi></p>
      <FormField :label="t('assign.group')"><RecordInput v-model="group" table="sys_user_group" :name="row?.assignment_group?.display_value" clearable /></FormField>
      <FormField :label="t('assign.person')" :hint="t('assign.personHint')"><RecordInput v-model="person" table="sys_user" :name="row?.assigned_to?.display_value" clearable /></FormField>
      <div role="alert"><p v-if="failure" class="font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
