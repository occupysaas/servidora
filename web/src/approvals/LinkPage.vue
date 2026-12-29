<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import { useSave } from '../admin/useSave'
import { catchFocus, pageHeading } from '../app/focus'
import { useUnsaved } from '../app/unsaved'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'
import { answerLink, getLink, type Approval } from './api'
import ApprovalForm from './ApprovalForm.vue'

// Where the link of an email leads. It works without signing in. Opening it
// changes nothing, because programs that check emails open links too.
const { t } = useI18n()
const route = useRoute()
const token = computed(() => route.hash.slice(1))
const approval = ref<Approval>()
const gone = ref(false)
const problem = ref('')
const saved = ref<'approved' | 'refused'>()
const reason = ref('')
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['reason'])
useUnsaved(() => !!reason.value)
async function load() {
  const now = token.value
  approval.value = saved.value = undefined
  gone.value = false
  problem.value = reason.value = ''
  reset()
  const { data, error, status } = await getLink(now)
  if (token.value !== now) return
  approval.value = data
  gone.value = status === 410
  problem.value = data || gone.value ? '' : error?.message ?? t('error.text')
}
watch(token, load, { immediate: true })
async function answer(approve: boolean) {
  const now = token.value
  const done = await save({ reason: approve || reason.value.trim() ? '' : t('approval.reasonMissing') }, async () => {
    const reply = await answerLink(now, approve, reason.value)
    if (token.value !== now) return reply
    if (reply.status === 410 || reply.status === 409) {
      reason.value = ''
      gone.value = true
    }
    return reply
  })
  if (token.value !== now) return void load() // another link was opened meanwhile
  void catchFocus(pageHeading)
  if (!done) return
  reason.value = ''
  saved.value = approve ? 'approved' : 'refused'
}
</script>

<template>
  <PageHeader :title="t('approval.one')" />
  <div role="status">
    <EmptyState v-if="saved" :title="t(saved === 'approved' ? 'approval.saidYes' : 'approval.saidNo')" :text="t('approval.savedText')" />
    <EmptyState v-else-if="gone" :title="t('approval.gone')" :text="t('approval.goneText')"><AppButton to="/approvals">{{ t('approval.see') }}</AppButton></EmptyState>
  </div>
  <template v-if="!saved && !gone">
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!approval" />
    <div v-else :id="id" class="max-w-prose">
      <h2 class="mb-4 text-xl tracking-normal normal-case wrap-anywhere"><bdi>{{ approval.name }}</bdi></h2>
      <ApprovalForm v-model:reason="reason" :approval="approval" :problem="problems.reason" :failure="failure" />
      <div v-if="approval.canAnswer" class="mt-6 flex flex-wrap justify-end gap-2">
        <AppButton variant="danger" :aria-busy="busy" @click="answer(false)">{{ t('approval.refuse') }}</AppButton>
        <AppButton variant="primary" :aria-busy="busy" @click="answer(true)">{{ t('approval.approve') }}</AppButton>
      </div>
    </div>
  </template>
</template>
