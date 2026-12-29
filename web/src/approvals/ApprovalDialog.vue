<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { answerApproval, getApproval, type Approval } from './api'
import ApprovalForm from './ApprovalForm.vue'

// One approval, to read and to answer.
const props = defineProps<{ id?: string }>()
const emit = defineEmits<{ close: []; answered: [] }>()
const { t } = useI18n()
const open = computed({ get: () => !!props.id, set: (is) => { if (!is) emit('close') } })
const approval = ref<Approval>()
const problem = ref('')
const reason = ref('')
const form = useId()
const { busy, problems, failure, reset, save } = useSave(form, ['reason'])
async function load() {
  const { id } = props
  approval.value = undefined
  problem.value = reason.value = ''
  reset()
  if (!id) return
  const { data, error } = await getApproval(id)
  if (props.id !== id) return
  approval.value = data
  problem.value = data ? '' : error?.message ?? t('error.text')
}
watch(() => props.id, load, { immediate: true })
async function answer(approve: boolean) {
  const { id } = approval.value!
  if (!await save({ reason: approve || reason.value.trim() ? '' : t('approval.reasonMissing') }, () => answerApproval(id, approve, reason.value))) return
  reason.value = ''
  emit('answered')
}
const title = computed(() => approval.value?.name || t('approval.one'))
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="!!reason" :busy="busy" :title="title">
    <template #title><bdi class="tracking-normal normal-case">{{ title }}</bdi></template>
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!approval" />
    <div v-else :id="form"><ApprovalForm v-model:reason="reason" :approval="approval" :problem="problems.reason" :failure="failure" /></div>
    <template v-if="approval?.canAnswer" #footer>
      <AppButton variant="danger" :aria-busy="busy" @click="answer(false)">{{ t('approval.refuse') }}</AppButton>
      <AppButton variant="primary" :aria-busy="busy" @click="answer(true)">{{ t('approval.approve') }}</AppButton>
    </template>
  </AppDialog>
</template>
