<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import { createPortalIncident, validateIncidentDraft, type PortalIncidentForm } from './api'

// Small modal for reporting a problem from the self-service portal.
const open = defineModel<boolean>('open', { required: true })
const props = defineProps<{ formOptions?: PortalIncidentForm }>()
const emit = defineEmits<{ created: [id: string] }>()
const { t } = useI18n()
const formId = useId()

const shortDescription = ref('')
const description = ref('')
const category = ref('')
const urgency = ref('')
const busy = ref(false)
const failure = ref('')
const errors = ref<Record<string, string>>({})

const defaultCategory = computed(() => props.formOptions?.defaultCategory || props.formOptions?.categories[0]?.value || '')
const defaultUrgency = computed(() => props.formOptions?.defaultUrgency || props.formOptions?.urgencies[0]?.value || '')

function resetForm() {
  shortDescription.value = ''
  description.value = ''
  category.value = defaultCategory.value
  urgency.value = defaultUrgency.value
  failure.value = ''
  errors.value = {}
}

watch(open, (is) => {
  if (is) resetForm()
}, { immediate: true })

const dirty = computed(() =>
  shortDescription.value.trim() !== '' ||
  description.value.trim() !== '' ||
  category.value !== defaultCategory.value ||
  urgency.value !== defaultUrgency.value,
)

async function submit() {
  if (busy.value) return
  failure.value = ''
  const checked = validateIncidentDraft({ shortDescription: shortDescription.value, description: description.value })
  const nextErrors: Record<string, string> = {}
  if (checked.shortDescription === 'missing') nextErrors.shortDescription = t('portal.summaryMissing')
  else if (checked.shortDescription === 'long') nextErrors.shortDescription = t('record.long', { max: 255 })
  if (checked.description === 'long') nextErrors.description = t('record.long', { max: 32000 })
  errors.value = nextErrors
  if (Object.keys(nextErrors).length) {
    void focusError(`#${CSS.escape(formId)}`)
    return
  }

  busy.value = true
  const { data, error } = await createPortalIncident({
    shortDescription: shortDescription.value.trim(),
    description: description.value.trim(),
    category: category.value,
    urgency: urgency.value,
  })
  busy.value = false
  if (data) {
    resetForm()
    await nextTick()
    open.value = false
    emit('created', data.id)
    return
  }
  errors.value = error?.fields ?? {}
  failure.value = Object.keys(errors.value).length ? '' : error?.message ?? t('error.connection')
  void focusError(`#${CSS.escape(formId)}`)
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="t('portal.reportTitle')">
    <form :id="formId" novalidate @submit.prevent="submit">
      <FormField
        :label="t('portal.summaryLabel')"
        :hint="t('portal.summaryHint')"
        :error="errors.shortDescription"
      >
        <TextInput v-model="shortDescription" :maxlength="255" autocomplete="off" />
      </FormField>

      <FormRow v-if="formOptions && (formOptions.categories.length || formOptions.urgencies.length)">
        <FormField v-if="formOptions.categories.length" :label="t('portal.categoryLabel')" :error="errors.category">
          <SelectInput v-model="category" :options="formOptions.categories" />
        </FormField>
        <FormField v-if="formOptions.urgencies.length" :label="t('portal.urgencyLabel')" :error="errors.urgency">
          <SelectInput v-model="urgency" :options="formOptions.urgencies" />
        </FormField>
      </FormRow>

      <FormField
        :label="t('portal.detailsLabel')"
        :hint="t('portal.detailsHint')"
        :error="errors.description"
      >
        <TextArea v-model="description" :maxlength="32000" />
      </FormField>

      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    </form>

    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="formId" variant="primary" :aria-busy="busy">
        {{ t(busy ? 'request.sending' : 'portal.reportSubmit') }}
      </AppButton>
    </template>
  </AppDialog>
</template>
