<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useFields } from '../records/fields'
import FormField from '../ui/FormField.vue'
import TextArea from '../ui/TextArea.vue'
import { stateNames, type Approval, type Fact } from './api'

// What an approval is about, and room for a reason. The page or dialog around it
// has the buttons.
defineProps<{ approval: Approval; problem?: string; failure?: string }>()
const reason = defineModel<string>('reason', { required: true })
const { t } = useI18n()
const { show, moment } = useFields()
const said = (f: Fact) => show({ name: '', label: f.label, type: f.type, decimals: /\.(\d+)$/.exec(f.value)?.[1]?.length }, { value: f.value, display_value: f.shown ?? f.value }) || '–'
</script>

<template>
  <dl class="mb-6 grid gap-x-6 gap-y-4 sm:grid-cols-2">
    <div><dt class="text-muted">{{ t('request.by') }}</dt><dd class="wrap-anywhere"><bdi>{{ approval.subject.openedBy || '–' }}</bdi></dd></div>
    <div><dt class="text-muted">{{ t('request.for') }}</dt><dd class="wrap-anywhere"><bdi>{{ approval.subject.requestedFor || '–' }}</bdi></dd></div>
    <div><dt class="text-muted">{{ t('approval.approver') }}</dt><dd class="wrap-anywhere"><bdi>{{ approval.approver || '–' }}</bdi></dd></div>
    <div><dt class="text-muted">{{ t('request.at') }}</dt><dd>{{ moment(approval.askedAt) }}</dd></div>
    <div v-for="(fact, i) in approval.subject.facts" :key="i" class="min-w-0"><dt class="text-muted"><bdi>{{ fact.label }}</bdi></dt><dd class="wrap-anywhere whitespace-pre-wrap" dir="auto">{{ said(fact) }}</dd></div>
  </dl>
  <FormField v-if="approval.canAnswer" :label="t('approval.reason')" :hint="t('approval.reasonHint')" :error="problem"><TextArea v-model="reason" maxlength="1000" /></FormField>
  <dl v-else class="grid gap-x-6 gap-y-4 border-t border-hair pt-4 sm:grid-cols-2">
    <div><dt class="text-muted">{{ t('request.state') }}</dt><dd class="font-bold">{{ t(stateNames[approval.state]) }}</dd></div>
    <div v-if="approval.decidedBy"><dt class="text-muted">{{ t('approval.by') }}</dt><dd class="wrap-anywhere"><bdi>{{ approval.decidedBy }}</bdi></dd></div>
    <div v-if="approval.reason" class="sm:col-span-2"><dt class="text-muted">{{ t('approval.reason') }}</dt><dd class="wrap-anywhere whitespace-pre-wrap" dir="auto">{{ approval.reason }}</dd></div>
  </dl>
  <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
</template>
