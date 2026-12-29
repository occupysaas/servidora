<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import FilesSection from '../records/FilesSection.vue'
import JournalSection from '../records/JournalSection.vue'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { getPortalIncident, type PortalIncident } from './api'

// Requester-visible incident detail view inside the portal modal. Never shows
// staff-only fields, work notes, or internal attachments.
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ loaded: [incident: PortalIncident]; changed: [] }>()
/** What isn't posted yet, for whoever closes the dialog around it. */
const drafts = defineModel<Record<string, string>>('drafts', { default: () => ({}) })
const { t } = useI18n()
const { moment } = useFields()

const incident = ref<PortalIncident>()
const missing = ref(false)
const problem = ref('')
let request = 0

async function load() {
  const now = ++request
  const { id } = props
  incident.value = undefined
  missing.value = false
  problem.value = ''
  const { data, error, status } = await getPortalIncident(id)
  if (now !== request || props.id !== id) return
  if (data) {
    incident.value = data
    emit('loaded', data)
  } else {
    missing.value = status === 404
    problem.value = error?.message ?? t('error.text')
  }
}

watch(() => props.id, () => void load(), { immediate: true })
</script>

<template>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
    <AppButton v-if="!missing" @click="load">{{ t('error.retry') }}</AppButton>
  </EmptyState>
  <LoadingSpinner v-else-if="!incident" />
  <template v-else>
    <dl class="mb-6 grid gap-x-6 gap-y-4 sm:grid-cols-2 lg:grid-cols-4">
      <div>
        <dt class="text-muted">{{ t('portal.statusLabel') }}</dt>
        <dd>
          <span
            class="inline-block rounded px-2 py-0.5 text-sm font-bold"
            :class="incident.active ? 'border border-rule bg-tag text-ink' : 'border border-selected-rule bg-selected text-selected-ink'"
          >
            <bdi>{{ incident.state }}</bdi>
          </span>
        </dd>
      </div>
      <div>
        <dt class="text-muted">{{ t('portal.categoryLabel') }}</dt>
        <dd class="wrap-anywhere"><bdi>{{ incident.category || '–' }}</bdi></dd>
      </div>
      <div>
        <dt class="text-muted">{{ t('portal.urgencyLabel') }}</dt>
        <dd class="wrap-anywhere"><bdi>{{ incident.urgency || '–' }}</bdi></dd>
      </div>
      <div>
        <dt class="text-muted">{{ t('portal.priorityLabel') }}</dt>
        <dd class="wrap-anywhere"><bdi>{{ incident.priority || '–' }}</bdi></dd>
      </div>
      <div>
        <dt class="text-muted">{{ t('portal.openedAt') }}</dt>
        <dd>{{ moment(incident.openedAt) }}</dd>
      </div>
      <div>
        <dt class="text-muted">{{ t('portal.updatedAt') }}</dt>
        <dd>{{ moment(incident.updatedAt) }}</dd>
      </div>
    </dl>

    <section v-if="incident.description" class="mb-6 rounded border border-hair p-4">
      <h3 class="mb-2 text-base font-bold">{{ t('portal.detailsLabel') }}</h3>
      <p class="wrap-anywhere whitespace-pre-wrap" dir="auto">{{ incident.description }}</p>
    </section>

    <section v-if="incident.resolvedAt || incident.closeCode || incident.closeNotes" class="mb-6 rounded border border-selected-rule bg-selected p-4 text-selected-ink">
      <h3 class="mb-2 text-base font-bold">{{ t('portal.resolutionTitle') }}</h3>
      <dl class="grid gap-x-6 gap-y-2 sm:grid-cols-2">
        <div v-if="incident.closeCode">
          <dt class="text-sm font-bold">{{ t('portal.resolutionCode') }}</dt>
          <dd class="wrap-anywhere"><bdi>{{ incident.closeCode }}</bdi></dd>
        </div>
        <div v-if="incident.resolvedAt">
          <dt class="text-sm font-bold">{{ t('portal.resolvedAt') }}</dt>
          <dd>{{ moment(incident.resolvedAt) }}</dd>
        </div>
      </dl>
      <p v-if="incident.closeNotes" class="mt-2 wrap-anywhere whitespace-pre-wrap" dir="auto">{{ incident.closeNotes }}</p>
    </section>

    <JournalSection v-model:drafts="drafts" table="incident" :id="incident.id" public-only @changed="emit('changed')" />
    <FilesSection table="incident" :id="incident.id" public-only @changed="emit('changed')" />
  </template>
</template>
