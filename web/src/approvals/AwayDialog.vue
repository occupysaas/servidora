<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import RecordInput from '../records/RecordInput.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import TextInput from '../ui/TextInput.vue'
import { setAbsence, type Absence } from './api'

// Chooses who answers approvals while someone is away.
const props = defineProps<{ absence: Absence }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [now: Absence] }>()
const { t } = useI18n()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['deputy', 'until'])
const begin = () => ({ deputy: props.absence.deputy, until: props.absence.until ?? '' })
const form = ref(begin())
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(begin()))
watch(open, (is) => {
  if (!is) return
  form.value = begin()
  reset()
}, { immediate: true })
async function submit() {
  const { deputy, until } = form.value
  const now = await save({ until: deputy && !until ? t('record.missing') : '', deputy: !deputy && until ? t('record.missing') : '' }, () => setAbsence(deputy, until || null))
  if (!now) return
  open.value = false
  emit('saved', now)
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t('away.title')">
    <p class="mb-4 text-muted">{{ t('away.text') }}</p>
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('away.deputy')" :error="problems.deputy"><RecordInput v-if="open" v-model="form.deputy" table="sys_user" :name="absence.deputyName" clearable /></FormField>
      <FormField :label="t('away.until')" :error="problems.until"><TextInput v-model="form.until" type="date" max="9999-12-31" /></FormField>
      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
