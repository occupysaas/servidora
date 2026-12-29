<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import StepControl from '../ui/StepControl.vue'
import { getHistory, type Form, type RecordChange } from './api'
import { useFields } from './fields'

// Who changed what in a record, the newest first.
const props = defineProps<{ form: Form; id: string }>()
const { t } = useI18n()
const { show, moment } = useFields()
const before = ref<number>()
const found = ref<{ changes: RecordChange[]; more: boolean }>()
const failed = ref(false)
const loading = ref(false)

async function load() {
  const from = before.value
  failed.value = false
  loading.value = true
  const { data } = await getHistory(props.form.name, props.id, from)
  if (before.value !== from) return
  loading.value = false
  if (data) found.value = data
  failed.value = !data
}
watch(before, load, { immediate: true })

type Change = RecordChange['fields'][number]
function shown(change: Change, value: Change['old']) {
  const field = props.form.fields.find((f) => f.name === change.field)
  if (!value.value) return t('history.empty')
  return (field ? show(field, { value: value.value, display_value: value.display }) : value.display) || t('history.hidden')
}
</script>

<template>
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <EmptyState v-else-if="!found.changes.length" :title="t('history.none')" quiet />
  <div v-else :aria-busy="loading">
    <LoadingSpinner v-if="loading" />
    <ol class="grid gap-4">
      <li v-for="change in found.changes" :key="change.version" class="rounded border border-hair p-4">
        <p class="mb-2 flex flex-wrap gap-x-3"><strong class="wrap-anywhere"><bdi>{{ change.by }}</bdi></strong> <time :datetime="change.at" class="text-muted">{{ moment(change.at) }}</time></p>
        <dl class="grid gap-2">
          <div v-for="field in change.fields" :key="field.field" class="grid gap-x-4 sm:grid-cols-[12rem_1fr]">
            <dt class="text-muted wrap-anywhere"><bdi>{{ field.label }}</bdi></dt>
            <dd class="wrap-anywhere whitespace-pre-wrap"><span class="sr-only">{{ t('history.before') }} </span><del class="text-muted"><bdi>{{ shown(field, field.old) }}</bdi></del> <span aria-hidden="true" class="inline-block rtl:-scale-x-100">→</span> <span class="sr-only">{{ t('history.after') }} </span><ins class="no-underline"><bdi>{{ shown(field, field.new) }}</bdi></ins></dd>
          </div>
        </dl>
      </li>
    </ol>
  </div>
  <StepControl v-model="before" :busy="loading" :older="!failed && found?.more ? found.changes.at(-1)!.version : undefined" />
</template>
