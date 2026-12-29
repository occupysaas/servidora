<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextArea from '../ui/TextArea.vue'
import TextInput from '../ui/TextInput.vue'
import {
  createIncidentArticle,
  filterUnlinkedSuggestions,
  formatArticleDraftText,
  getArticleDraft,
  getIncidentArticles,
  getIncidentSuggestions,
  isSafeArticleUrl,
  linkIncidentArticle,
  listSophidoraSpaces,
  unlinkIncidentArticle,
  type ArticleDraft,
  type ArticleLink,
  type ArticleSuggestion,
  type IncidentArticlesResponse,
  type SophidoraSpace,
} from './api'

// Linked Sophidora articles, live page suggestions, and starting a new article
// from a resolved incident. Degrades cleanly when Sophidora isn't installed.
const props = defineProps<{ id: string }>()
const { t } = useI18n()
const { moment } = useFields()

const state = ref<IncidentArticlesResponse>()
const loading = ref(false)
const problem = ref('')
const actionError = ref('')

const searchQuery = ref('')
const suggestions = ref<ArticleSuggestion[]>([])
const suggestionsLoading = ref(false)
const suggestionsProblem = ref('')
const linkingPage = ref('')
const unlinkingId = ref('')

let listRequest = 0
let searchController: AbortController | undefined

async function loadArticles() {
  const now = ++listRequest
  loading.value = true
  problem.value = ''
  actionError.value = ''
  const { data, error } = await getIncidentArticles(props.id)
  if (now !== listRequest) return
  loading.value = false
  if (!data) {
    problem.value = error?.message ?? t('error.text')
    return
  }
  state.value = data
  if (data.configured && data.canWrite) {
    void loadSuggestions('')
  } else {
    suggestions.value = []
    suggestionsProblem.value = ''
  }
}

async function loadSuggestions(query: string) {
  searchController?.abort()
  const mine = searchController = new AbortController()
  suggestionsLoading.value = true
  suggestionsProblem.value = ''
  const { data, error } = await getIncidentSuggestions(props.id, query, mine.signal)
  if (mine.signal.aborted) return
  suggestionsLoading.value = false
  if (!data) {
    suggestionsProblem.value = error?.message ?? t('error.connection')
    return
  }
  if (!query) searchQuery.value = data.query
  suggestions.value = filterUnlinkedSuggestions(data.suggestions, state.value?.articles ?? [])
}

watch(() => props.id, () => {
  state.value = undefined
  searchQuery.value = ''
  suggestions.value = []
  void loadArticles()
}, { immediate: true })

const visibleSuggestions = computed(() => filterUnlinkedSuggestions(suggestions.value, state.value?.articles ?? []))

async function linkSuggestion(item: ArticleSuggestion) {
  if (linkingPage.value) return
  actionError.value = ''
  linkingPage.value = item.pageId
  const { data, error } = await linkIncidentArticle(props.id, {
    pageId: item.pageId,
    title: item.title,
    url: item.url,
    spaceId: item.spaceId,
    spaceName: item.spaceName,
  })
  linkingPage.value = ''
  if (!data) {
    actionError.value = error?.message ?? t('error.connection')
    return
  }
  if (state.value) {
    state.value = { ...state.value, articles: [data, ...state.value.articles] }
  }
}

async function unlink(item: ArticleLink) {
  if (unlinkingId.value) return
  actionError.value = ''
  unlinkingId.value = item.id
  const { ok, error } = await unlinkIncidentArticle(props.id, item.id)
  unlinkingId.value = ''
  if (!ok) {
    actionError.value = error?.message ?? t('error.connection')
    return
  }
  if (state.value) {
    state.value = { ...state.value, articles: state.value.articles.filter((a) => a.id !== item.id) }
    if (state.value.configured) void loadSuggestions(searchQuery.value)
  }
}

// Manual URL link dialog (works with or without Sophidora).
const manualFormId = useId()
const manualOpen = ref(false)
const manualTitle = ref('')
const manualUrl = ref('')
const manualBusy = ref(false)
const manualProblems = ref<Record<string, string>>({})
const manualFailure = ref('')

function openManual() {
  manualTitle.value = ''
  manualUrl.value = ''
  manualProblems.value = {}
  manualFailure.value = ''
  manualOpen.value = true
}

async function submitManual() {
  if (manualBusy.value) return
  manualFailure.value = ''
  const errs: Record<string, string> = {}
  if (!manualTitle.value.trim()) errs.title = t('record.missing')
  if (!isSafeArticleUrl(manualUrl.value)) errs.url = t('articles.urlInvalid')
  manualProblems.value = errs
  if (Object.keys(errs).length) return void focusError(`#${manualFormId}`)
  manualBusy.value = true
  const { data, error } = await linkIncidentArticle(props.id, {
    title: manualTitle.value.trim(),
    url: manualUrl.value.trim(),
  })
  manualBusy.value = false
  if (!data) {
    manualProblems.value = error?.fields ?? {}
    manualFailure.value = error?.message ?? t('error.connection')
    return void focusError(`#${manualFormId}`)
  }
  manualOpen.value = false
  if (state.value) {
    state.value = { ...state.value, articles: [data, ...state.value.articles] }
  }
}

// Start a Sophidora article (or offline outline) from a resolved incident.
const createFormId = useId()
const createOpen = ref(false)
const createLoading = ref(false)
const createBusy = ref(false)
const createFailure = ref('')
const createStart = ref('')
const createNow = computed(() => JSON.stringify([draftTitle.value, draftSummary.value, draftResolution.value]))
const createProblems = ref<Record<string, string>>({})
const spaces = ref<SophidoraSpace[]>([])
const spaceId = ref('')
const draftTitle = ref('')
const draftSummary = ref('')
const draftResolution = ref('')
const offlineDraft = ref<ArticleDraft>()
const offlineOpen = ref(false)
const copied = ref(false)

const spaceOptions = computed(() => spaces.value.map((s) => ({ value: s.id, label: `${s.name} (${s.key})` })))
const offlineOutline = computed(() => (offlineDraft.value ? formatArticleDraftText(offlineDraft.value, t) : ''))

async function openStartArticle() {
  actionError.value = ''
  createFailure.value = ''
  createProblems.value = {}
  createLoading.value = true
  createStart.value = createNow.value
  if (state.value?.configured) {
    createOpen.value = true
    const [draftRes, spacesRes] = await Promise.all([getArticleDraft(props.id), listSophidoraSpaces()])
    createLoading.value = false
    if (!draftRes.data) {
      createFailure.value = draftRes.error?.message ?? t('error.text')
      return
    }
    draftTitle.value = draftRes.data.title
    draftSummary.value = draftRes.data.summary
    draftResolution.value = draftRes.data.resolution
    createStart.value = createNow.value
    if (!spacesRes.data) {
      createFailure.value = spacesRes.error?.message ?? t('error.connection')
      return
    }
    spaces.value = spacesRes.data.spaces
    spaceId.value = spacesRes.data.defaultSpaceId || spacesRes.data.spaces[0]?.id || ''
  } else {
    offlineDraft.value = undefined
    copied.value = false
    offlineOpen.value = true
    const draftRes = await getArticleDraft(props.id)
    createLoading.value = false
    if (!draftRes.data) {
      createFailure.value = draftRes.error?.message ?? t('error.text')
      return
    }
    offlineDraft.value = draftRes.data
  }
}

async function submitCreate() {
  if (createBusy.value) return
  createFailure.value = ''
  const errs: Record<string, string> = {}
  if (!spaceId.value) errs.spaceId = t('articles.spaceMissing')
  if (!draftTitle.value.trim()) errs.title = t('record.missing')
  createProblems.value = errs
  if (Object.keys(errs).length) return void focusError(`#${createFormId}`)
  createBusy.value = true
  const { data, error } = await createIncidentArticle(props.id, {
    spaceId: spaceId.value,
    title: draftTitle.value.trim(),
    summary: draftSummary.value.trim(),
    resolution: draftResolution.value.trim(),
  })
  createBusy.value = false
  if (!data) {
    createProblems.value = error?.fields ?? {}
    createFailure.value = error?.message ?? t('error.connection')
    return void focusError(`#${createFormId}`)
  }
  createOpen.value = false
  if (state.value) {
    state.value = { ...state.value, articles: [data, ...state.value.articles] }
  }
}

async function copyOutline() {
  if (!offlineOutline.value) return
  try {
    await navigator.clipboard.writeText(offlineOutline.value)
    copied.value = true
  } catch {
    copied.value = false
  }
}
</script>

<template>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem">
    <AppButton @click="loadArticles">{{ t('error.retry') }}</AppButton>
  </EmptyState>
  <LoadingSpinner v-else-if="loading && !state" />
  <div v-else-if="state" class="space-y-6">
    <section>
      <div class="mb-3 flex flex-wrap items-center justify-between gap-2 border-b border-hair pb-2">
        <h3 class="text-lg font-bold">{{ t('articles.linked') }}</h3>
        <div v-if="state.canWrite" class="flex flex-wrap gap-2">
          <AppButton v-if="state.resolved && state.configured" variant="primary" @click="openStartArticle">{{ t('articles.start') }}</AppButton>
          <AppButton v-else-if="state.resolved && !state.configured" variant="primary" @click="openStartArticle">{{ t('articles.startOffline') }}</AppButton>
          <AppButton @click="openManual">{{ t('articles.linkManual') }}</AppButton>
        </div>
      </div>

      <div role="alert">
        <p v-if="actionError" class="mb-3 font-bold text-accent">{{ actionError }}</p>
      </div>

      <EmptyState v-if="!state.articles.length" :title="t('articles.linkedNone')" quiet />
      <ul v-else class="divide-y divide-hair">
        <li v-for="article in state.articles" :key="article.id" class="flex flex-wrap items-center justify-between gap-3 py-3">
          <div class="min-w-0 grow">
            <a
              v-if="isSafeArticleUrl(article.url)"
              :href="article.url"
              target="_blank"
              rel="noopener noreferrer"
              class="inline-flex min-h-6 items-center font-bold text-accent underline wrap-anywhere hover:text-accent-hover"
            >
              <bdi>{{ article.title }}</bdi>
            </a>
            <span v-else class="font-bold wrap-anywhere"><bdi>{{ article.title }}</bdi></span>
            <p class="mt-0.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted">
              <span v-if="article.spaceName"><bdi>{{ article.spaceName }}</bdi></span>
              <span v-if="article.createdFromIncident" class="font-bold text-ink">{{ t('articles.createdFrom') }}</span>
              <span v-if="article.linkedBy"><bdi>{{ article.linkedBy }}</bdi></span>
              <span>{{ moment(article.linkedAt) }}</span>
            </p>
          </div>
          <AppButton
            v-if="state.canWrite"
            variant="danger"
            :aria-label="t('articles.unlinkLabel', { title: article.title })"
            :aria-busy="unlinkingId === article.id"
            @click="unlink(article)"
          >
            {{ t('articles.unlink') }}
          </AppButton>
        </li>
      </ul>
    </section>

    <section v-if="state.canWrite">
      <h3 class="mb-3 border-b border-hair pb-2 text-lg font-bold">{{ t('articles.suggested') }}</h3>
      <p v-if="!state.configured" class="text-muted">{{ t('articles.notConfigured') }}</p>
      <template v-else>
        <form class="mb-4" @submit.prevent="loadSuggestions(searchQuery)">
          <FormRow class="sm:grid-cols-[1fr_auto]!">
            <FormField :label="t('articles.searchLabel')">
              <TextInput v-model="searchQuery" maxlength="200" />
            </FormField>
            <FormActions>
              <AppButton type="submit" :aria-busy="suggestionsLoading">{{ t('articles.search') }}</AppButton>
            </FormActions>
          </FormRow>
        </form>

        <EmptyState v-if="suggestionsProblem" :title="t('error.title')" :text="suggestionsProblem">
          <AppButton @click="loadSuggestions(searchQuery)">{{ t('error.retry') }}</AppButton>
        </EmptyState>
        <LoadingSpinner v-else-if="suggestionsLoading" />
        <EmptyState v-else-if="!visibleSuggestions.length" :title="t('articles.suggestedNone')" quiet />
        <ul v-else class="divide-y divide-hair">
          <li v-for="item in visibleSuggestions" :key="item.pageId" class="flex flex-wrap items-start justify-between gap-3 py-3">
            <div class="min-w-0 grow">
              <a
                v-if="isSafeArticleUrl(item.url)"
                :href="item.url"
                target="_blank"
                rel="noopener noreferrer"
                class="inline-flex min-h-6 items-center font-bold text-accent underline wrap-anywhere hover:text-accent-hover"
              >
                <bdi>{{ item.title }}</bdi>
              </a>
              <span v-else class="font-bold wrap-anywhere"><bdi>{{ item.title }}</bdi></span>
              <p v-if="item.spaceName" class="text-sm text-muted"><bdi>{{ item.spaceName }}</bdi></p>
              <p v-if="item.excerpt" class="mt-1 text-sm text-muted wrap-anywhere" dir="auto">{{ item.excerpt }}</p>
            </div>
            <AppButton
              v-if="state.canWrite"
              :aria-busy="linkingPage === item.pageId"
              @click="linkSuggestion(item)"
            >
              {{ t(linkingPage === item.pageId ? 'articles.linking' : 'articles.link') }}
            </AppButton>
          </li>
        </ul>
      </template>
    </section>

    <AppDialog v-model:open="manualOpen" :busy="manualBusy" :dirty="!!(manualTitle || manualUrl)" :title="t('articles.linkManualTitle')">
      <form :id="manualFormId" novalidate @submit.prevent="submitManual">
        <FormField :label="t('articles.articleTitle')" :error="manualProblems.title">
          <TextInput v-model="manualTitle" maxlength="255" />
        </FormField>
        <FormField :label="t('articles.url')" :error="manualProblems.url">
          <TextInput v-model="manualUrl" maxlength="2000" />
        </FormField>
        <div role="alert"><p v-if="manualFailure" class="font-bold text-accent">{{ manualFailure }}</p></div>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="manualFormId" variant="primary" :aria-busy="manualBusy">{{ t(manualBusy ? 'articles.linking' : 'articles.link') }}</AppButton>
      </template>
    </AppDialog>

    <AppDialog v-model:open="createOpen" :busy="createBusy" :dirty="!createLoading && createNow !== createStart" :title="t('articles.createTitle')">
      <LoadingSpinner v-if="createLoading" />
      <form v-else :id="createFormId" novalidate @submit.prevent="submitCreate">
        <FormField :label="t('articles.space')" :error="createProblems.spaceId">
          <SelectInput v-model="spaceId" :options="spaceOptions" />
        </FormField>
        <FormField :label="t('articles.articleTitle')" :error="createProblems.title">
          <TextInput v-model="draftTitle" maxlength="255" />
        </FormField>
        <FormField :label="t('articles.summary')" :error="createProblems.summary">
          <TextArea v-model="draftSummary" maxlength="32000" />
        </FormField>
        <FormField :label="t('articles.resolution')" :error="createProblems.resolution">
          <TextArea v-model="draftResolution" maxlength="32000" />
        </FormField>
        <div role="alert"><p v-if="createFailure" class="font-bold text-accent">{{ createFailure }}</p></div>
      </form>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
        <AppButton type="submit" :form="createFormId" variant="primary" :aria-busy="createBusy" :disabled="createLoading">
          {{ t(createBusy ? 'articles.creating' : 'articles.createSubmit') }}
        </AppButton>
      </template>
    </AppDialog>

    <AppDialog v-model:open="offlineOpen" wide :title="t('articles.draftTitle')">
      <LoadingSpinner v-if="createLoading" />
      <template v-else>
        <p class="mb-3 text-muted">{{ t('articles.draftText') }}</p>
        <div role="alert"><p v-if="createFailure" class="mb-3 font-bold text-accent">{{ createFailure }}</p></div>
        <pre v-if="offlineOutline" class="max-h-96 overflow-auto rounded border border-hair p-3 font-mono text-sm whitespace-pre-wrap wrap-anywhere" dir="auto">{{ offlineOutline }}</pre>
        <p role="status" class="mt-2 font-bold">{{ copied ? t('articles.copied') : '' }}</p>
      </template>
      <template #footer="{ close }">
        <AppButton @click="close">{{ t('action.close') }}</AppButton>
        <AppButton v-if="offlineOutline" variant="primary" @click="copyOutline">{{ t('articles.copy') }}</AppButton>
      </template>
    </AppDialog>
  </div>
</template>
