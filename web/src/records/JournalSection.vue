<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import StepControl from '../ui/StepControl.vue'
import TextArea from '../ui/TextArea.vue'
import { useFields } from './fields'
import { addJournalEntry, defaultJournalField, getJournal, type JournalPage } from './journal'

// Paginated stream of comments and internal work notes on a record, with a
// visually distinct composer so staff never post an internal note as a comment.
const props = defineProps<{ table: string; id: string; version?: number; publicOnly?: boolean }>()
const emit = defineEmits<{ changed: [] }>()
/** What isn't posted yet, by field, so that a note never turns into a comment. */
const drafts = defineModel<Record<string, string>>('drafts', { default: () => ({}) })
const { t } = useI18n()
const { moment } = useFields()
const composerId = useId()

const filterField = ref('')
const before = ref<number>()
const page = ref<JournalPage>()
const loading = ref(false)
const failed = ref(false)

const selectedField = ref('')
const draft = computed({
  get: () => drafts.value[selectedField.value] ?? '',
  set: (text) => (drafts.value = { ...drafts.value, [selectedField.value]: text }),
})
const draftError = ref('')
const postError = ref('')
const posting = ref(false)

/** Counts how often the list started again, because the way back is another one then. */
const walk = ref(0)
function newest() {
  before.value = undefined
  walk.value++
}

let request = 0
async function load() {
  const now = ++request
  failed.value = false
  loading.value = true
  const { data } = await getJournal(props.table, props.id, {
    field: props.publicOnly ? 'comments' : filterField.value || undefined,
    before: before.value,
  })
  if (now !== request) return
  loading.value = false
  if (data) {
    page.value = props.publicOnly
      ? {
          ...data,
          fields: data.fields.filter((f) => !f.internal),
          entries: data.entries.filter((e) => !e.internal),
        }
      : data
    if (!page.value.fields.some((f) => f.name === selectedField.value && f.write)) {
      selectedField.value = defaultJournalField(page.value.fields)
    }
  } else {
    failed.value = true
  }
}

watch(
  () => `${props.table}/${props.id}/${props.version ?? 0}`,
  () => {
    filterField.value = ''
    newest()
    draftError.value = ''
    postError.value = ''
    void load()
  },
  { immediate: true },
)
watch(() => `${props.table}/${props.id}`, () => (drafts.value = {}))

watch([filterField, before], () => void load())

function chooseFilter(name: string) {
  if (filterField.value === name) return
  newest()
  filterField.value = name
}

const readableFields = computed(() => page.value?.fields ?? [])
const writableFields = computed(() => readableFields.value.filter((f) => f.write))
const activeField = computed(() => writableFields.value.find((f) => f.name === selectedField.value))
const activeIsInternal = computed(() => !!activeField.value?.internal)

function selectComposer(name: string) {
  selectedField.value = name
  draftError.value = ''
  postError.value = ''
}

async function submit() {
  if (posting.value || !activeField.value) return
  draftError.value = ''
  postError.value = ''
  const { name } = activeField.value
  const written = draft.value
  const at = `${props.table}/${props.id}`
  const text = written.trim()
  if (!text) {
    draftError.value = t('journal.missing')
    return
  }
  posting.value = true
  const { data, error } = await addJournalEntry(props.table, props.id, name, text)
  posting.value = false
  if (at !== `${props.table}/${props.id}`) return
  if (!data) {
    draftError.value = error?.fields?.body ?? ''
    postError.value = draftError.value ? '' : error?.message ?? t('error.connection')
    return
  }
  // What was written meanwhile stays.
  if (drafts.value[name] === written) drafts.value = { ...drafts.value, [name]: '' }
  newest()
  emit('changed')
  await load()
}
</script>

<template>
  <section class="mt-6" :aria-label="t(publicOnly ? 'portal.comments' : 'journal.title')">
    <p class="mb-3 border-b border-hair pb-1 text-lg font-bold">{{ t(publicOnly ? 'portal.comments' : 'journal.title') }}</p>

    <EmptyState v-if="failed && !page" :title="t('error.title')" :text="t('error.text')">
      <AppButton @click="load">{{ t('error.retry') }}</AppButton>
    </EmptyState>
    <LoadingSpinner v-else-if="!page" />
    <template v-else>
      <div
        v-if="writableFields.length"
        class="mb-5 rounded border p-4"
        :class="activeIsInternal ? 'border-dashed border-accent border-s-4 bg-accent-soft' : 'border-hair border-s-4 border-s-selected-rule bg-bg'"
        :data-journal-mode="activeIsInternal ? 'internal' : 'public'"
      >
        <div v-if="writableFields.length > 1" class="mb-3 flex flex-wrap gap-1 border-b border-hair" role="group" :aria-label="t('journal.kind')">
          <AppButton
            v-for="f in writableFields"
            :key="f.name"
            variant="tab"
            :aria-pressed="selectedField === f.name"
            @click="selectComposer(f.name)"
          >
            <bdi>{{ f.label }}</bdi>
            <span
              class="rounded px-1.5 py-0.5 text-xs font-bold"
              :class="f.internal ? 'bg-accent text-accent-ink' : 'border border-selected-rule bg-selected text-selected-ink'"
            >
              {{ t(f.internal ? 'journal.staffOnly' : 'journal.requesterVisible') }}
            </span>
          </AppButton>
        </div>

        <form :id="composerId" novalidate @submit.prevent="submit">
          <FormField
            :label="publicOnly ? t('portal.addComment') : (activeField?.label ?? t('journal.title'))"
            :hint="publicOnly ? undefined : t(activeIsInternal ? 'journal.noteHint' : 'journal.commentHint')"
            :error="draftError"
          >
            <TextArea v-model="draft" :maxlength="100000" />
          </FormField>
          <div role="alert"><p v-if="postError" class="mb-2 font-bold text-accent">{{ postError }}</p></div>
          <div class="flex flex-wrap items-center gap-2" :class="publicOnly ? 'justify-end' : 'justify-between'">
            <span
              v-if="!publicOnly"
              class="inline-block rounded px-2 py-0.5 text-xs font-bold"
              :class="activeIsInternal ? 'bg-accent text-accent-ink' : 'border border-selected-rule bg-selected text-selected-ink'"
            >
              {{ t(activeIsInternal ? 'journal.staffOnly' : 'journal.requesterVisible') }}
            </span>
            <AppButton type="submit" :variant="activeIsInternal ? 'secondary' : 'primary'" :aria-busy="posting">
              {{ posting ? t('state.saving') : t(activeIsInternal ? 'journal.addNote' : 'journal.postComment') }}
            </AppButton>
          </div>
        </form>
      </div>

      <div v-if="readableFields.length > 1" class="mb-4 flex flex-wrap gap-1 border-b border-hair" role="group" :aria-label="t('journal.filter')">
        <AppButton variant="tab" :aria-pressed="filterField === ''" @click="chooseFilter('')">{{ t('journal.all') }}</AppButton>
        <AppButton
          v-for="f in readableFields"
          :key="f.name"
          variant="tab"
          :aria-pressed="filterField === f.name"
          @click="chooseFilter(f.name)"
        >
          <bdi>{{ f.label }}</bdi>
        </AppButton>
      </div>

      <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')">
        <AppButton @click="load">{{ t('error.retry') }}</AppButton>
      </EmptyState>
      <EmptyState v-else-if="!page.entries.length" :title="t(publicOnly ? 'portal.noComments' : 'journal.none')" quiet />
      <div v-else :aria-busy="loading">
        <LoadingSpinner v-if="loading" />
        <ol class="grid gap-3">
          <li
            v-for="entry in page.entries"
            :key="entry.id"
            class="rounded border p-4"
            :class="entry.internal ? 'border-dashed border-accent border-s-4 bg-accent-soft' : 'border-hair border-s-4 border-s-selected-rule bg-bg'"
            :data-journal-entry="entry.internal ? 'internal' : 'public'"
          >
            <div class="mb-2 flex flex-wrap items-center justify-between gap-2">
              <p class="flex flex-wrap items-baseline gap-x-2">
                <strong class="wrap-anywhere"><bdi>{{ entry.byName || entry.by }}</bdi></strong>
                <span v-if="entry.byName && entry.byName !== entry.by" class="text-sm text-muted wrap-anywhere"><bdi>{{ entry.by }}</bdi></span>
                <time :datetime="entry.at" class="text-sm text-muted">{{ moment(entry.at) }}</time>
              </p>
              <span v-if="!publicOnly" class="flex flex-wrap items-center gap-2">
                <span class="text-sm font-bold"><bdi>{{ entry.label }}</bdi></span>
                <span
                  class="rounded px-2 py-0.5 text-xs font-bold"
                  :class="entry.internal ? 'bg-accent text-accent-ink' : 'border border-selected-rule bg-selected text-selected-ink'"
                >
                  {{ t(entry.internal ? 'journal.staffOnly' : 'journal.requesterVisible') }}
                </span>
              </span>
            </div>
            <p class="wrap-anywhere whitespace-pre-wrap" dir="auto">{{ entry.body }}</p>
          </li>
        </ol>
      </div>
      <StepControl
        :key="walk"
        v-model="before"
        :busy="loading"
        :older="!failed && page.more && page.entries.length ? page.entries.at(-1)!.id : undefined"
      />
    </template>
  </section>
</template>
