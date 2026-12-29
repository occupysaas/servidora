<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import EmptyState from '../ui/EmptyState.vue'
import FileInput from '../ui/FileInput.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { useFields } from './fields'
import {
  deleteFile,
  fileDownloadURL,
  formatSize,
  getFiles,
  uploadFile,
  validateFileChoice,
  type Attachment,
  type AttachmentList,
} from './journal'

// Files attached to a record, with upload and optional staff-only visibility.
const props = defineProps<{ table: string; id: string; version?: number; publicOnly?: boolean }>()
const emit = defineEmits<{ changed: [] }>()
const { t } = useI18n()
const { moment } = useFields()

const list = ref<AttachmentList>()
const failed = ref(false)
const loading = ref(false)
const chosen = ref<File>()
const internal = ref(false)
const inputKey = ref(0)
const uploadError = ref('')
const uploading = ref(false)

const deleting = ref<Attachment>()
const deleteBusy = ref(false)
const deleteError = ref('')

let request = 0
async function load() {
  const now = ++request
  failed.value = false
  loading.value = true
  const { data } = await getFiles(props.table, props.id)
  if (now !== request) return
  loading.value = false
  if (data) {
    list.value = props.publicOnly
      ? { ...data, canUploadInternal: false, files: data.files.filter((f) => !f.internal) }
      : data
  } else failed.value = true
}

watch(
  () => `${props.table}/${props.id}/${props.version ?? 0}`,
  () => {
    list.value = undefined
    chosen.value = undefined
    internal.value = false
    uploadError.value = ''
    deleting.value = undefined
    deleteError.value = ''
    inputKey.value++
    void load()
  },
  { immediate: true },
)

const visible = computed(() => failed.value || !list.value || list.value.canUpload || list.value.files.length > 0)
const deleteOpen = computed({
  get: () => !!deleting.value,
  set: (is) => {
    if (!is) {
      deleting.value = undefined
      deleteError.value = ''
    }
  },
})

function pick(file: File | undefined) {
  chosen.value = file
  uploadError.value = ''
}

async function attach() {
  if (uploading.value || !list.value) return
  uploadError.value = ''
  const problem = validateFileChoice(chosen.value, list.value.maxBytes)
  if (problem) {
    uploadError.value =
      problem === 'missing' ? t('files.missing')
        : problem === 'empty' ? t('files.empty')
          : problem === 'large' ? t('files.large', { max: Math.round(list.value.maxBytes / (1024 * 1024)) })
            : t('files.badName')
    return
  }
  uploading.value = true
  const { data, error } = await uploadFile(props.table, props.id, chosen.value!, !props.publicOnly && list.value.canUploadInternal && internal.value)
  uploading.value = false
  if (!data) {
    uploadError.value = error?.fields?.file ?? error?.message ?? t('error.connection')
    return
  }
  chosen.value = undefined
  internal.value = false
  inputKey.value++
  list.value = { ...list.value, files: [data, ...list.value.files] }
  emit('changed')
  await load()
}

async function confirmDelete() {
  if (deleteBusy.value || !deleting.value) return
  deleteBusy.value = true
  deleteError.value = ''
  const { ok, error } = await deleteFile(props.table, props.id, deleting.value.id)
  deleteBusy.value = false
  if (!ok) {
    deleteError.value = error?.message ?? t('error.connection')
    return
  }
  const { id } = deleting.value
  if (list.value) list.value = { ...list.value, files: list.value.files.filter((f) => f.id !== id) }
  deleting.value = undefined
  emit('changed')
  await load()
}
</script>

<template>
  <section v-if="visible" class="mt-6" :aria-label="t('files.title')">
    <p class="mb-3 border-b border-hair pb-1 text-lg font-bold">{{ t('files.title') }}</p>

    <EmptyState v-if="failed && !list" :title="t('error.title')" :text="t('error.text')">
      <AppButton @click="load">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="!list" />
    <template v-else>
      <form v-if="list.canUpload" class="mb-4" novalidate @submit.prevent="attach">
        <FormRow class="sm:grid-cols-[1fr_auto]!">
          <FormField
            :label="t('files.choose')"
            :hint="t('files.limitHint', { max: Math.round(list.maxBytes / (1024 * 1024)) })"
            :error="uploadError"
          >
            <FileInput :key="inputKey" :disabled="uploading" @choose="pick" />
          </FormField>
          <FormActions>
            <AppButton type="submit" :aria-busy="uploading">{{ t(uploading ? 'files.uploading' : 'files.attach') }}</AppButton>
          </FormActions>
        </FormRow>
        <CheckBox
          v-if="list.canUploadInternal"
          v-model="internal"
          :disabled="uploading"
          :label="t('files.internalLabel')"
          :hint="t('files.internalHint')"
        />
      </form>

      <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
      <LoadingSpinner v-if="loading" />
      <EmptyState v-if="!list.files.length" :title="t('files.none')" quiet />
      <ul v-else class="grid gap-2">
        <li
          v-for="file in list.files"
          :key="file.id"
          class="flex flex-wrap items-center justify-between gap-3 rounded border p-3"
          :class="file.internal ? 'border-dashed border-accent border-s-4 bg-accent-soft' : 'border-hair bg-bg'"
          :data-file-entry="file.internal ? 'internal' : 'public'"
        >
          <div class="min-w-0 grow">
            <p class="flex flex-wrap items-center gap-2">
              <strong class="wrap-anywhere"><bdi>{{ file.fileName }}</bdi></strong>
              <span v-if="file.internal" class="rounded bg-accent px-2 py-0.5 text-xs font-bold text-accent-ink">
                {{ t('journal.staffOnly') }}
              </span>
            </p>
            <p class="text-sm text-muted">
              <span>{{ formatSize(file.size) }}</span>
              <span> · </span>
              <span class="wrap-anywhere"><bdi>{{ file.byName || file.by }}</bdi></span>
              <span> · </span>
              <time :datetime="file.at">{{ moment(file.at) }}</time>
            </p>
          </div>
          <div class="flex flex-wrap items-center gap-2">
            <AppButton :href="fileDownloadURL(table, id, file.id)" download>{{ t('files.download') }}</AppButton>
            <AppButton v-if="file.canDelete" variant="danger" @click="deleting = file">{{ t('action.delete') }}</AppButton>
          </div>
        </li>
      </ul>

      <AppDialog v-model:open="deleteOpen" :busy="deleteBusy" :title="t('files.deleteQuestion')">
        <p class="wrap-anywhere"><bdi>{{ deleting?.fileName }}</bdi></p>
        <p class="mt-2">{{ t('files.deleteText') }}</p>
        <div role="alert"><p v-if="deleteError" class="mt-2 font-bold text-accent">{{ deleteError }}</p></div>
        <template #footer="{ close }">
          <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
          <AppButton variant="danger" :aria-busy="deleteBusy" @click="confirmDelete">{{ t(deleteBusy ? 'state.deleting' : 'action.delete') }}</AppButton>
        </template>
      </AppDialog>
    </template>
  </section>
</template>
