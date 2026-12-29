<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { catchFocus, pageHeading } from '../app/focus'
import { getApprovals, stateNames, type Line as ApprovalLine } from '../approvals/api'
import ApprovalDialog from '../approvals/ApprovalDialog.vue'
import { getCatalog, type Catalog } from '../catalog/api'
import ItemDialog from '../catalog/ItemDialog.vue'
import { useFields } from '../records/fields'
import type { Request } from '../requests/api'
import { useBasketStore } from '../requests/basket'
import BasketDialog from '../requests/BasketDialog.vue'
import RequestDetails from '../requests/RequestDetails.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import SelectInput from '../ui/SelectInput.vue'
import TabList from '../ui/TabList.vue'
import TabPanel from '../ui/TabPanel.vue'
import TextInput from '../ui/TextInput.vue'
import { useTabs } from '../ui/tabs'
import {
  formatTicketKey,
  getPortalHome,
  getPortalTickets,
  parseTicketKey,
  type PortalHome,
  type PortalIncident,
  type PortalTicketList,
  type TicketKind,
} from './api'
import PortalIncidentDetails from './PortalIncidentDetails.vue'
import ReportProblemDialog from './ReportProblemDialog.vue'

// Clean self-service portal home for non-staff requesters (and previewable by
// staff): report a problem, browse and submit catalog requests, search/view
// one's own open and closed tickets, comment/attach files, and answer approvals.
const size = 60
const { t, n } = useI18n()
const { moment } = useFields()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const basket = useBasketStore()

const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : '')
const change = (query: LocationQueryRaw) => router.push({ query: { ...route.query, ...query } })

// Portal summary (open tickets count, waiting approvals count, incident form options).
const home = ref<PortalHome>()
const homeError = ref('')
let homeAbort: AbortController | undefined

async function loadHome() {
  homeAbort?.abort()
  const { signal } = (homeAbort = new AbortController())
  homeError.value = ''
  const { data, error } = await getPortalHome(signal)
  if (signal.aborted) return
  if (data) home.value = data
  else homeError.value = error?.message ?? t('error.text')
}

// Top-level portal tabs.
const tabModel = computed({
  get: () => one('tab') || 'tickets',
  set: (key) => void change({ tab: key === 'tickets' ? undefined : key, page: undefined }),
})
const tabList = computed(() => [
  {
    key: 'tickets',
    label: home.value?.openTickets ? t('portal.tabTicketsCount', { count: n(home.value.openTickets) }) : t('portal.tabTickets'),
  },
  { key: 'catalog', label: t('portal.tabCatalog') },
  {
    key: 'approvals',
    label: home.value?.waitingApprovals ? t('portal.tabApprovalsCount', { count: n(home.value.waitingApprovals) }) : t('portal.tabApprovals'),
  },
])
const { active } = useTabs(() => tabList.value, tabModel)

// --- Tickets tab ---
const ticketText = ref(one('q'))
const ticketKind = computed<string>({
  get: () => {
    const k = one('kind')
    return k === 'incident' || k === 'request' ? k : ''
  },
  set: (kind) => void change({ kind: kind === 'incident' || kind === 'request' ? kind : undefined, page: undefined }),
})
const ticketStatus = computed<string>({
  get: () => {
    const s = one('status')
    return s === 'open' || s === 'closed' ? s : ''
  },
  set: (status) => void change({ status: status === 'open' || status === 'closed' ? status : undefined, page: undefined }),
})
const page = computed({
  get: () => Math.max(1, Math.trunc(Number(one('page'))) || 1),
  set: (p) => void change({ page: p > 1 ? p : undefined }),
})
const ticketKindOptions = computed(() => [
  { value: '', label: t('portal.kindAll') },
  { value: 'incident', label: t('portal.kindIncident') },
  { value: 'request', label: t('portal.kindRequest') },
])
const ticketStatusOptions = computed(() => [
  { value: '', label: t('portal.statusAll') },
  { value: 'open', label: t('portal.statusOpen') },
  { value: 'closed', label: t('portal.statusClosed') },
])

const tickets = ref<PortalTicketList>()
const ticketsProblem = ref('')
const ticketsLoading = ref(false)
let ticketsAbort: AbortController | undefined

async function loadTickets() {
  ticketsAbort?.abort()
  const { signal } = (ticketsAbort = new AbortController())
  ticketsProblem.value = ''
  ticketsLoading.value = true
  const { data, error } = await getPortalTickets(
    {
      kind: ticketKind.value as TicketKind | '',
      status: ticketStatus.value as 'open' | 'closed' | '',
      text: ticketText.value.trim(),
      offset: (page.value - 1) * size,
    },
    signal,
  )
  if (signal.aborted) return
  ticketsLoading.value = false
  if (data && !data.tickets.length && page.value > 1) return void change({ page: undefined })
  if (data) tickets.value = data
  else ticketsProblem.value = error?.message ?? t('error.text')
}

let ticketTimer: ReturnType<typeof setTimeout> | undefined
watch(ticketText, () => {
  clearTimeout(ticketTimer)
  ticketTimer = setTimeout(() => {
    if (active.value !== 'tickets') return
    if (page.value === 1) void loadTickets()
    else page.value = 1
  }, 200)
})

// --- Catalog tab ---
const catalogText = ref('')
const catalogCategory = computed({
  get: () => one('category'),
  set: (id) => void change({ category: id || undefined, page: undefined }),
})
const catalog = ref<Catalog>()
const catalogProblem = ref('')
const catalogLoading = ref(false)
let catalogAbort: AbortController | undefined

async function loadCatalog() {
  catalogAbort?.abort()
  const { signal } = (catalogAbort = new AbortController())
  catalogProblem.value = ''
  catalogLoading.value = true
  const { data, error } = await getCatalog(catalogText.value.trim(), catalogCategory.value, (page.value - 1) * size, signal)
  if (signal.aborted) return
  catalogLoading.value = false
  if (data && !data.items.length && page.value > 1) return void change({ page: undefined })
  if (data) catalog.value = data
  else catalogProblem.value = error?.message ?? t('error.text')
}

let catalogTimer: ReturnType<typeof setTimeout> | undefined
watch(catalogText, () => {
  clearTimeout(catalogTimer)
  catalogTimer = setTimeout(() => {
    if (active.value !== 'catalog') return
    if (page.value === 1) void loadCatalog()
    else page.value = 1
  }, 200)
})

const categoryOptions = computed(() => [
  { value: '', label: t('catalog.all') },
  ...(catalog.value?.categories ?? []).map((c) => ({ value: c.id, label: c.name })),
])
const categoryAbout = computed(() => catalog.value?.categories.find((c) => c.id === catalogCategory.value)?.description)

// --- Approvals tab ---
const approvalView = computed<string>({
  get: () => (one('approvals') === 'answered' ? 'answered' : 'waiting'),
  set: (v) => void change({ approvals: v === 'answered' ? 'answered' : undefined, page: undefined }),
})
const approvals = ref<{ approvals: ApprovalLine[]; total: number }>()
const approvalsProblem = ref('')
const approvalsLoading = ref(false)
let approvalsAbort: AbortController | undefined

async function loadApprovals() {
  approvalsAbort?.abort()
  const { signal } = (approvalsAbort = new AbortController())
  approvalsProblem.value = ''
  approvalsLoading.value = true
  const { data, error } = await getApprovals(approvalView.value === 'answered', (page.value - 1) * size, signal)
  if (signal.aborted) return
  approvalsLoading.value = false
  if (data && !data.approvals.length && page.value > 1) return void change({ page: undefined })
  if (data) approvals.value = data
  else approvalsProblem.value = error?.message ?? t('error.text')
}

const approvalFilterOptions = computed(() => [
  { value: 'waiting', label: t('approval.waiting') },
  { value: 'answered', label: t('approval.answered') },
])

// Load active tab data whenever filters or active tab change.
watch(
  [active, page, ticketKind, ticketStatus, catalogCategory, approvalView],
  () => {
    if (active.value === 'tickets') void loadTickets()
    else if (active.value === 'catalog') void loadCatalog()
    else if (active.value === 'approvals') void loadApprovals()
  },
  { immediate: true },
)

void loadHome()

onBeforeUnmount(() => {
  clearTimeout(ticketTimer)
  clearTimeout(catalogTimer)
  homeAbort?.abort()
  ticketsAbort?.abort()
  catalogAbort?.abort()
  approvalsAbort?.abort()
})

// --- Modals ---
const reporting = computed({
  get: () => one('report') === '1',
  set: (is) => void change({ report: is ? '1' : undefined }),
})
const basketOpen = ref(false)
const basketEntry = computed(() => basket.entries.find((e) => String(e.key) === one('entry') && e.item === one('item')))

const openTicket = computed(() => parseTicketKey(one('open')))
const ticketDialogOpen = computed({
  get: () => !!openTicket.value,
  set: (is) => {
    if (!is) void change({ open: undefined })
  },
})
const loadedIncident = ref<PortalIncident>()
const loadedRequest = ref<Request>()
const drafts = ref<Record<string, string>>({})
const unsent = computed(() => Object.values(drafts.value).some((text) => text.trim()))
watch(() => one('open'), () => {
  loadedIncident.value = undefined
  loadedRequest.value = undefined
  drafts.value = {}
})
const ticketDialogTitle = computed(() => {
  if (openTicket.value?.kind === 'incident') {
    return loadedIncident.value
      ? `${loadedIncident.value.number}: ${loadedIncident.value.shortDescription}`
      : t('portal.incidentTitle')
  }
  return loadedRequest.value
    ? `${loadedRequest.value.number}: ${loadedRequest.value.shortDescription}`
    : t('request.title')
})

function onIncidentCreated(id: string) {
  void loadHome()
  void loadTickets()
  void change({ tab: undefined, page: undefined, report: undefined, open: formatTicketKey('incident', id) })
}

function onRequestSent(id: string) {
  void loadHome()
  void loadTickets()
  void change({ tab: undefined, page: undefined, item: undefined, entry: undefined, open: formatTicketKey('request', id) })
}

function onBasketKept() {
  void change({ item: undefined, entry: undefined })
  basketOpen.value = true
}

function onTicketChanged() {
  void loadHome()
  if (active.value === 'tickets') void loadTickets()
}

async function onApprovalAnswered() {
  await change({ approval: undefined })
  await Promise.all([loadHome(), loadApprovals()])
  void catchFocus(pageHeading)
}
</script>

<template>
  <div class="mx-auto max-w-5xl">
    <PageHeader :title="t('portal.title')">
      <AppButton v-if="basket.entries.length" variant="primary" @click="basketOpen = true">
        {{ t('basket.open', { count: n(basket.entries.length) }) }}
      </AppButton>
      <AppButton v-if="home?.canReportProblem" variant="primary" @click="reporting = true">
        {{ t('portal.reportAction') }}
      </AppButton>
      <AppButton v-if="session.user?.staff" to="/">
        {{ t('portal.staffWorkspace') }}
      </AppButton>
    </PageHeader>

    <p class="mb-6 max-w-prose text-muted">{{ t('portal.subtitle') }}</p>

    <EmptyState v-if="homeError && !home" :title="t('error.title')" :text="homeError">
      <AppButton @click="loadHome">{{ t('error.retry') }}</AppButton>
    </EmptyState>

    <!-- Quick actions -->
    <ul v-else class="mb-8 grid gap-3 sm:grid-cols-2 lg:grid-cols-3" :aria-label="t('portal.quickActions')">
      <li v-if="home?.canReportProblem">
        <button
          type="button"
          class="grid h-full w-full cursor-pointer content-start gap-1 rounded border border-hair p-4 text-start wrap-anywhere hover:border-rule hover:bg-tag"
          @click="reporting = true"
        >
          <span class="text-lg font-bold text-accent">{{ t('portal.reportAction') }}</span>
          <span class="text-sm text-muted">{{ t('portal.reportCardText') }}</span>
        </button>
      </li>
      <li>
        <button
          type="button"
          class="grid h-full w-full cursor-pointer content-start gap-1 rounded border border-hair p-4 text-start wrap-anywhere hover:border-rule hover:bg-tag"
          @click="active = 'catalog'"
        >
          <span class="text-lg font-bold">{{ t('portal.requestCardTitle') }}</span>
          <span class="text-sm text-muted">{{ t('portal.requestCardText') }}</span>
        </button>
      </li>
      <li>
        <button
          type="button"
          class="grid h-full w-full cursor-pointer content-start gap-1 rounded border border-hair p-4 text-start wrap-anywhere hover:border-rule hover:bg-tag"
          @click="active = 'tickets'"
        >
          <span class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-lg font-bold">{{ t('portal.tabTickets') }}</span>
            <span v-if="home" class="rounded bg-tag px-2 py-0.5 text-sm font-bold text-ink">
              {{ t('portal.openBadge', { count: n(home.openTickets) }) }}
            </span>
          </span>
          <span class="text-sm text-muted">{{ t('portal.ticketsCardText') }}</span>
        </button>
      </li>
      <li v-if="home?.waitingApprovals">
        <button
          type="button"
          class="grid h-full w-full cursor-pointer content-start gap-1 rounded border border-accent bg-accent-soft p-4 text-start wrap-anywhere hover:border-accent-hover"
          @click="active = 'approvals'"
        >
          <span class="flex flex-wrap items-center justify-between gap-2">
            <span class="text-lg font-bold">{{ t('portal.tabApprovals') }}</span>
            <span class="rounded bg-accent px-2 py-0.5 text-sm font-bold text-accent-ink">
              {{ n(home.waitingApprovals) }}
            </span>
          </span>
          <span class="text-sm text-ink">{{ t('portal.approvalsCardText') }}</span>
        </button>
      </li>
      <li v-if="home?.knowledgeUrl">
        <a
          :href="home.knowledgeUrl"
          target="_blank"
          rel="noopener noreferrer"
          class="grid h-full w-full content-start gap-1 rounded border border-hair p-4 text-start wrap-anywhere hover:border-rule hover:bg-tag"
        >
          <span class="text-lg font-bold">{{ t('portal.articlesTitle') }}</span>
          <span class="text-sm text-muted">{{ t('portal.articlesText') }}</span>
        </a>
      </li>
    </ul>

    <TabList class="mb-6" :label="t('portal.sections')" />

    <!-- My tickets -->
    <TabPanel tab="tickets">
      <template v-if="active === 'tickets'">
        <FormRow class="mb-2">
          <FormField :label="t('portal.searchTickets')">
            <TextInput v-model="ticketText" type="search" autocomplete="off" :maxlength="200" />
          </FormField>
          <FormField :label="t('portal.filterType')">
            <SelectInput v-model="ticketKind" :options="ticketKindOptions" />
          </FormField>
          <FormField :label="t('portal.filterStatus')">
            <SelectInput v-model="ticketStatus" :options="ticketStatusOptions" />
          </FormField>
        </FormRow>

        <EmptyState v-if="ticketsProblem" :title="t('error.title')" :text="ticketsProblem">
          <AppButton @click="loadTickets">{{ t('error.retry') }}</AppButton>
        </EmptyState>
        <LoadingSpinner v-else-if="!tickets" />
        <EmptyState
          v-else-if="!tickets.total"
          :title="t('portal.noTickets')"
          :text="ticketText || ticketKind || ticketStatus ? t('portal.noTicketsFiltered') : t('portal.noTicketsText')"
        >
          <AppButton v-if="home?.canReportProblem && !ticketText && !ticketKind && !ticketStatus" variant="primary" @click="reporting = true">
            {{ t('portal.reportAction') }}
          </AppButton>
        </EmptyState>
        <div v-else :aria-busy="ticketsLoading">
          <ul class="grid gap-2">
            <li v-for="ticket in tickets.tickets" :key="`${ticket.kind}-${ticket.id}`">
              <button
                type="button"
                class="grid w-full cursor-pointer items-center gap-x-4 gap-y-1 rounded border border-hair px-4 py-3 text-start wrap-anywhere hover:border-rule hover:bg-tag sm:grid-cols-[8.5rem_1fr_auto_auto]"
                @click="change({ open: formatTicketKey(ticket.kind, ticket.id) })"
              >
                <span class="flex flex-wrap items-center gap-1.5 text-sm text-muted">
                  <span class="rounded border border-hair bg-tag px-1.5 py-0.5 text-xs font-bold text-ink">
                    {{ t(ticket.kind === 'incident' ? 'portal.badgeIncident' : 'portal.badgeRequest') }}
                  </span>
                  <bdi>{{ ticket.number }}</bdi>
                </span>
                <span class="font-bold"><bdi>{{ ticket.shortDescription }}</bdi></span>
                <span
                  class="justify-self-start rounded px-2 py-0.5 text-sm font-bold"
                  :class="ticket.active ? 'bg-tag text-ink' : 'border border-selected-rule bg-selected text-selected-ink'"
                >
                  <bdi>{{ ticket.state }}</bdi>
                </span>
                <span class="text-sm text-muted">{{ moment(ticket.updatedAt) }}</span>
              </button>
            </li>
          </ul>
          <PageControl v-model="page" :size="size" :total="tickets.total" />
        </div>
      </template>
    </TabPanel>

    <!-- Service catalog -->
    <TabPanel tab="catalog">
      <template v-if="active === 'catalog'">
        <FormRow class="max-w-2xl">
          <FormField :label="t('catalog.find')">
            <TextInput v-model="catalogText" type="search" autocomplete="off" :maxlength="200" />
          </FormField>
          <FormField :label="t('catalog.category')">
            <SelectInput v-model="catalogCategory" :options="categoryOptions" />
          </FormField>
        </FormRow>
        <p v-if="categoryAbout" class="mb-4 max-w-prose text-muted wrap-anywhere" dir="auto">{{ categoryAbout }}</p>

        <EmptyState v-if="catalogProblem" :title="t('error.title')" :text="catalogProblem">
          <AppButton @click="loadCatalog">{{ t('error.retry') }}</AppButton>
        </EmptyState>
        <LoadingSpinner v-else-if="!catalog" />
        <EmptyState v-else-if="!catalog.items.length" :title="t('catalog.none')" />
        <div v-else :aria-busy="catalogLoading">
          <ul class="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <li v-for="item in catalog.items" :key="item.id">
              <button
                type="button"
                class="grid h-full w-full cursor-pointer content-start gap-1 rounded border border-hair p-4 text-start wrap-anywhere hover:border-rule hover:bg-tag"
                @click="change({ item: item.id })"
              >
                <span class="text-lg font-bold"><bdi>{{ item.name }}</bdi></span>
                <span v-if="item.shortDescription"><bdi>{{ item.shortDescription }}</bdi></span>
                <span v-if="item.category && !catalogCategory" class="text-sm text-muted"><bdi>{{ item.category }}</bdi></span>
              </button>
            </li>
          </ul>
          <PageControl v-model="page" :size="size" :total="catalog.total" />
        </div>
      </template>
    </TabPanel>

    <!-- Approvals -->
    <TabPanel tab="approvals">
      <template v-if="active === 'approvals'">
        <FormRow class="max-w-xs">
          <FormField :label="t('portal.approvalFilter')">
            <SelectInput v-model="approvalView" :options="approvalFilterOptions" />
          </FormField>
        </FormRow>

        <EmptyState v-if="approvalsProblem" :title="t('error.title')" :text="approvalsProblem">
          <AppButton @click="loadApprovals">{{ t('error.retry') }}</AppButton>
        </EmptyState>
        <LoadingSpinner v-else-if="!approvals" />
        <EmptyState v-else-if="!approvals.total" :title="t('approval.none')" :text="t('approval.noneText')" />
        <div v-else :aria-busy="approvalsLoading">
          <ul class="grid gap-2">
            <li v-for="line in approvals.approvals" :key="line.id">
              <button
                type="button"
                class="grid w-full cursor-pointer gap-x-4 gap-y-1 rounded border border-hair px-4 py-3 text-start wrap-anywhere hover:border-rule hover:bg-tag sm:grid-cols-[8rem_1fr_11rem_11rem]"
                @click="change({ approval: line.id })"
              >
                <span class="text-muted"><bdi>{{ line.number }}</bdi></span>
                <span class="font-bold"><bdi>{{ line.name }}</bdi></span>
                <span v-if="approvalView === 'waiting'"><bdi>{{ line.openedBy }}</bdi></span>
                <span v-else>{{ t(stateNames[line.state]) }}</span>
                <span class="text-muted">{{ moment(line.askedAt) }}</span>
              </button>
            </li>
          </ul>
          <PageControl v-model="page" :size="size" :total="approvals.total" />
        </div>
      </template>
    </TabPanel>

    <!-- Modals -->
    <ReportProblemDialog v-model:open="reporting" :form-options="home?.incidentForm" @created="onIncidentCreated" />

    <AppDialog v-model:open="ticketDialogOpen" :dirty="unsent" large :title="ticketDialogTitle">
      <template #title><bdi class="tracking-normal normal-case">{{ ticketDialogTitle }}</bdi></template>
      <PortalIncidentDetails
        v-if="openTicket?.kind === 'incident'"
        v-model:drafts="drafts"
        :id="openTicket.id"
        @loaded="loadedIncident = $event"
        @changed="onTicketChanged"
      />
      <RequestDetails
        v-else-if="openTicket?.kind === 'request'"
        v-model:drafts="drafts"
        :id="openTicket.id"
        portal
        @loaded="loadedRequest = $event"
      />
    </AppDialog>

    <ItemDialog
      portal
      :id="one('item') || undefined"
      :entry="basketEntry"
      @close="change({ item: undefined, entry: undefined })"
      @sent="onRequestSent"
      @kept="onBasketKept"
    />
    <BasketDialog
      v-model:open="basketOpen"
      @sent="onRequestSent"
      @edit="change({ item: $event.item, entry: $event.key })"
    />
    <ApprovalDialog
      :id="one('approval') || undefined"
      @close="change({ approval: undefined })"
      @answered="onApprovalAnswered"
    />
  </div>
</template>
