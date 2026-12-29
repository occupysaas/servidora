<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import { getActions } from '../records/api'
import RecordInput from '../records/RecordInput.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import type { Step } from './api'

// Adds or changes one task of an item. The list of them saves it.
const props = defineProps<{ step?: Step }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ done: [step: Step] }>()
const { t } = useI18n()
const id = useId()
const begin = () => ({ shortDescription: props.step?.shortDescription ?? '', description: props.step?.description ?? '', group: props.step?.group ?? '' })
const form = ref(begin())
const problem = ref('')
const busy = ref(false)
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(begin()))
watch(open, (is) => {
  if (!is) return
  form.value = begin()
  problem.value = ''
}, { immediate: true })
async function submit() {
  if (busy.value) return
  const { shortDescription, description, group } = form.value
  problem.value = shortDescription.trim() ? '' : t('record.missing')
  if (problem.value) return void focusError(`#${id}`)
  busy.value = true
  const groupName = !group || group === props.step?.group ? props.step?.groupName : (await getActions('sys_user_group', group)).data?.title
  busy.value = false
  open.value = false
  emit('done', { shortDescription: shortDescription.trim(), ...(description.trim() ? { description: description.trim() } : {}), ...(group ? { group, groupName } : {}) })
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="t(step ? 'step.edit' : 'step.new')">
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('step.label')" :error="problem"><TextInput v-model="form.shortDescription" dir="auto" maxlength="255" autocomplete="off" /></FormField>
      <FormField :label="t('step.description')"><TextArea v-model="form.description" maxlength="10000" /></FormField>
      <FormField v-if="open" class="max-w-md" :label="t('step.group')" :hint="t('step.groupHint')"><RecordInput v-model="form.group" table="sys_user_group" :name="step?.groupName" clearable /></FormField>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t('filter.apply') }}</AppButton>
    </template>
  </AppDialog>
</template>
