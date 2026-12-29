<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAbsence, type Absence } from '../approvals/api'
import AwayDialog from '../approvals/AwayDialog.vue'
import { useFields } from '../records/fields'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageHeader from '../ui/PageHeader.vue'

const { t } = useI18n()
const session = useSessionStore()
const busy = ref(false)
const failed = ref(false)

const { show } = useFields()
const absence = ref<Absence>()
const problem = ref(false)
const choosing = ref(false)
async function load() {
  problem.value = false
  absence.value = (await getAbsence()).data
  problem.value = !absence.value
}
onMounted(load)
const until = computed(() => show({ name: '', label: '', type: 'date' }, { value: absence.value?.until ?? '', display_value: '' }))

async function signOut() {
  busy.value = true
  failed.value = false
  const { done, url } = await session.signOut()
  if (url) location.assign(url)
  failed.value = !done
  busy.value = false
}
</script>

<template>
  <PageHeader :title="t('account.title')"><AppButton :disabled="busy" @click="signOut">{{ t('account.signOut') }}</AppButton></PageHeader>
  <div role="alert"><p v-if="failed" class="mb-4 font-bold text-accent">{{ t('account.signOutFailed') }}</p></div>
  <dl v-if="session.user" class="grid max-w-prose gap-4">
    <div><dt class="text-muted">{{ t('account.name') }}</dt><dd class="font-bold"><bdi>{{ session.user.name }}</bdi></dd></div>
    <div><dt class="text-muted">{{ t('signIn.email') }}</dt><dd class="font-bold wrap-anywhere"><bdi>{{ session.user.email }}</bdi></dd></div>
  </dl>
  <p v-if="session.user?.administrator" class="mt-4 inline-block rounded bg-selected px-3 py-1 font-bold text-selected-ink">{{ t('account.administrator') }}</p>
  <section class="mt-8 max-w-prose border-t border-hair pt-6">
    <h2 class="mb-2 text-xl">{{ t('away.title') }}</h2>
    <p class="mb-4 text-muted">{{ t('away.text') }}</p>
    <LoadingSpinner v-if="!absence && !problem" />
    <EmptyState v-else-if="!absence" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <template v-else>
      <dl v-if="absence.deputy" class="mb-4 grid gap-4 sm:grid-cols-2">
        <div><dt class="text-muted">{{ t('away.deputy') }}</dt><dd class="font-bold wrap-anywhere"><bdi>{{ absence.deputyName }}</bdi></dd></div>
        <div><dt class="text-muted">{{ t('away.until') }}</dt><dd class="font-bold">{{ until }}</dd></div>
      </dl>
      <AppButton @click="choosing = true">{{ t(absence.deputy ? 'action.edit' : 'away.choose') }}</AppButton>
      <AwayDialog v-model:open="choosing" :absence="absence" @saved="absence = $event" />
    </template>
  </section>
</template>
