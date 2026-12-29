<script setup lang="ts">
import { ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { saveEmailTemplate, type EmailTemplate } from './api'

const props = defineProps<{ template?: EmailTemplate; placeholders: readonly string[] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [template: EmailTemplate] }>()
const { t } = useI18n()
const formId = useId()

const name = ref('')
const enabled = ref(true)
const subject = ref('')
const body = ref('')
const fieldErrors = ref<Record<string, string>>({})
const failure = ref('')
const saving = ref(false)

watch(
  () => [open.value, props.template?.event],
  () => {
    if (!open.value || !props.template) return
    name.value = props.template.name
    enabled.value = props.template.enabled
    subject.value = props.template.subject
    body.value = props.template.body
    fieldErrors.value = {}
    failure.value = ''
  },
  { immediate: true },
)

async function submit() {
  if (saving.value || !props.template) return
  fieldErrors.value = {}
  failure.value = ''
  if (!name.value.trim()) fieldErrors.value.name = t('emailAdmin.templateNameMissing')
  if (!subject.value.trim()) fieldErrors.value.subject = t('emailAdmin.templateSubjectMissing')
  if (!body.value.trim()) fieldErrors.value.body = t('emailAdmin.templateBodyMissing')
  if (Object.keys(fieldErrors.value).length) return

  saving.value = true
  const { data, error } = await saveEmailTemplate(props.template.event, {
    name: name.value.trim(),
    enabled: enabled.value,
    subject: subject.value.trim(),
    body: body.value.trim(),
  })
  saving.value = false
  if (!data) {
    fieldErrors.value = error?.fields ?? {}
    failure.value = Object.keys(fieldErrors.value).length ? '' : error?.message ?? t('error.connection')
    return
  }
  emit('saved', data)
  open.value = false
}
</script>

<template>
  <AppDialog v-model:open="open" :busy="saving" :title="t('emailAdmin.editTemplate')">
    <form :id="formId" novalidate @submit.prevent="submit">
      <div class="mb-3">
        <CheckBox v-model="enabled" :label="t('emailAdmin.templateEnabled')" />
      </div>
      <FormField :label="t('emailAdmin.templateName')" :error="fieldErrors.name">
        <TextInput v-model="name" :maxlength="100" />
      </FormField>
      <FormField :label="t('emailAdmin.templateSubject')" :error="fieldErrors.subject">
        <TextInput v-model="subject" :maxlength="255" />
      </FormField>
      <FormField :label="t('emailAdmin.templateBody')" :error="fieldErrors.body">
        <TextArea v-model="body" :maxlength="20000" />
      </FormField>
      <p v-if="placeholders.length" class="mb-3 text-sm text-muted">
        {{ t('emailAdmin.placeholders') }}
        <code v-for="(p, i) in placeholders" :key="p" dir="ltr" class="ms-1 rounded bg-tag px-1 py-0.5 text-ink">{{ '{' + p + '}' }}<span v-if="i < placeholders.length - 1"> </span></code>
      </p>
      <div role="alert"><p v-if="failure" class="font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="formId" variant="primary" :aria-busy="saving">
        {{ t(saving ? 'state.saving' : 'action.save') }}
      </AppButton>
    </template>
  </AppDialog>
</template>
