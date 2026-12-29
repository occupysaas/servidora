<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import type { Rule } from '../approvals/api'
import RuleDialog from '../approvals/RuleDialog.vue'
import { getForm, type Form } from '../records/api'
import RecordEditor from '../records/RecordEditor.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import { getPlanned, getSettings, most, setSettings, type Planned } from './api'
import { daysOf, isMonth, monthAfter, nameOf, on } from './month'

// Changes by the days they are planned for. A phone gets a list of the days that
// have some. The address has the month.
const inDay = 3
const { t, locale, n } = useI18n()
const route = useRoute()
const router = useRouter()
const session = useSessionStore()
const today = new Date()
const month = computed({
  get: () => (typeof route.query.month === 'string' && isMonth(route.query.month) ? route.query.month : nameOf(today)),
  set: (to) => void router.push({ query: { ...route.query, month: to === nameOf(today) ? undefined : to } }),
})
const days = computed(() => daysOf(month.value, locale.value))
const inMonth = (day: Date) => nameOf(day) === month.value
const format = (options: Intl.DateTimeFormatOptions) => new Intl.DateTimeFormat(locale.value, options)
const title = computed(() => format({ month: 'long', year: 'numeric' }).format(days.value.find(inMonth)))
const weekday = computed(() => format({ weekday: 'short' }))
const whole = computed(() => format({ dateStyle: 'full' }))
const hour = computed(() => format({ timeStyle: 'short' }))
const time = (change: Planned, day: Date) => (change.start < day ? t('change.goesOn') : hour.value.format(change.start))

const found = ref<Planned[]>()
const problem = ref('')
let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  problem.value = ''
  const after = (day: Date) => new Date(day.getFullYear(), day.getMonth(), day.getDate() + 1)
  const own = days.value.filter(inMonth)
  let { data, error } = await getPlanned(days.value[0]!, after(days.value.at(-1)!), signal)
  // The month itself matters more than the days around it.
  if (data && data.length >= most) ({ data, error } = await getPlanned(own[0]!, after(own.at(-1)!), signal))
  if (signal.aborted) return
  if (data) found.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch(days, () => {
  found.value = undefined
  void load()
}, { immediate: true })
onBeforeUnmount(() => running?.abort())
const cells = computed(() => days.value.map((day) => ({ day, changes: on(found.value ?? [], day) })))
const busy = computed(() => cells.value.filter(({ day, changes }) => inMonth(day) && changes.length))

const link = (change: Planned) => `/records/change_request?open=change_request/${change.id}`
const opened = ref<Date>()
const size = 100
const page = ref(1)
watch(opened, () => (page.value = 1))
const listed = computed(() => (opened.value ? on(found.value ?? [], opened.value) : []))
const listing = computed({ get: () => !!opened.value, set: (is) => { if (!is) opened.value = undefined } })

const form = ref<Form>()
void getForm('change_request').then(({ data }) => (form.value = data))
const adding = ref(false)
const rule = ref<Rule>()
const ruling = ref(false)
const failed = ref(false)
async function choose() {
  const { data } = await getSettings()
  failed.value = !data
  if (!data) return
  rule.value = data.authorize ?? undefined
  ruling.value = true
}
</script>

<template>
  <PageHeader :title="t('change.title')">
    <AppButton v-if="session.user?.administrator" @click="choose">{{ t('change.arrange') }}</AppButton>
    <AppButton v-if="form?.create" to="/records/standard_change_template">{{ t('change.templates') }}</AppButton>
    <AppButton to="/records/change_request">{{ t('change.all') }}</AppButton>
    <AppButton v-if="form?.create" variant="primary" @click="adding = true">{{ t('change.new') }}</AppButton>
  </PageHeader>
  <div role="alert"><p v-if="failed" class="mb-4 font-bold text-accent">{{ t('error.connection') }}</p></div>
  <div class="mb-4 flex flex-wrap items-center gap-2">
    <h2 class="grow text-xl tracking-normal normal-case" aria-live="polite">{{ title }}</h2>
    <div class="flex flex-wrap gap-2 max-md:w-full">
      <AppButton class="max-md:grow" @click="month = monthAfter(month, -1)">{{ t('change.previous') }}</AppButton>
      <AppButton class="max-md:grow" :disabled="month === nameOf(today)" @click="month = nameOf(today)">{{ t('change.today') }}</AppButton>
      <AppButton class="max-md:grow" @click="month = monthAfter(month, 1)">{{ t('change.next') }}</AppButton>
    </div>
  </div>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <template v-else>
    <p v-if="found.length >= most" class="mb-4 font-bold">{{ t('change.tooMany') }}</p>
    <div class="hidden md:block">
      <table class="w-full table-fixed border-collapse">
        <caption class="sr-only">{{ title }}</caption>
        <thead><tr><th v-for="day in days.slice(0, 7)" :key="day.getDay()" scope="col" class="border border-hair p-2 text-start text-muted">{{ weekday.format(day) }}</th></tr></thead>
        <tbody>
          <tr v-for="week in cells.length / 7" :key="week">
            <td v-for="{ day, changes } in cells.slice(week * 7 - 7, week * 7)" :key="day.getTime()" class="h-28 border border-hair p-1 align-top">
              <p class="mb-1 px-1" :class="{ 'text-muted': !inMonth(day), 'font-bold': inMonth(day) }"><time :datetime="`${nameOf(day)}-${String(day.getDate()).padStart(2, '0')}`" :aria-current="day.toDateString() === today.toDateString() ? 'date' : undefined" class="aria-[current=date]:rounded aria-[current=date]:bg-selected aria-[current=date]:px-2 aria-[current=date]:text-selected-ink">{{ n(day.getDate()) }}</time></p>
              <ul v-if="changes.length" class="grid grid-cols-[minmax(0,1fr)] gap-1">
                <li v-for="change in changes.slice(0, inDay)" :key="change.id"><RouterLink :to="link(change)" class="flex min-h-6 items-center gap-1 rounded bg-tag px-1 text-sm hover:underline"><span class="shrink-0 text-muted rtl:data-on:-scale-x-100" :data-on="change.start < day || undefined" :aria-hidden="change.start < day">{{ change.start < day ? '→' : time(change, day) }}</span><span v-if="change.start < day" class="sr-only">{{ time(change, day) }}</span><span dir="auto" class="min-w-0 truncate">{{ change.name || change.number }}</span></RouterLink></li>
                <li v-if="changes.length > inDay"><button type="button" class="min-h-6 cursor-pointer px-1 text-sm font-bold text-accent underline hover:text-accent-hover" :aria-label="t('change.moreOn', { n: n(changes.length - inDay), day: whole.format(day) })" @click="opened = day">{{ t('change.more', { n: n(changes.length - inDay) }) }}</button></li>
              </ul>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="md:hidden">
      <EmptyState v-if="!busy.length" :title="t('change.none')" :text="t('change.noneText')" />
      <section v-for="{ day, changes } in busy" :key="day.getTime()" class="mb-6">
        <h3 class="mb-2 border-b border-hair pb-1 text-lg font-bold">{{ whole.format(day) }}</h3>
        <ul class="grid gap-2">
          <li v-for="change in changes.slice(0, inDay)" :key="change.id"><RouterLink :to="link(change)" class="block rounded border border-hair px-4 py-3 wrap-anywhere"><span class="text-muted">{{ time(change, day) }}, <bdi>{{ change.state }}</bdi></span><span class="block font-bold"><bdi>{{ change.name || change.number }}</bdi></span></RouterLink></li>
        </ul>
        <AppButton v-if="changes.length > inDay" class="mt-2" :aria-label="t('change.moreOn', { n: n(changes.length - inDay), day: whole.format(day) })" @click="opened = day">{{ t('change.more', { n: n(changes.length - inDay) }) }}</AppButton>
      </section>
    </div>
  </template>
  <AppDialog v-model:open="listing" wide :title="opened ? t('change.onDay', { day: whole.format(opened) }) : ''">
    <ul v-if="opened">
      <li v-for="change in listed.slice(page * size - size, page * size)" :key="change.id" class="border-b border-hair"><RouterLink :to="link(change)" class="flex min-h-11 flex-wrap items-center gap-x-4 py-1 wrap-anywhere hover:underline"><span class="text-muted">{{ time(change, opened) }}</span><bdi class="grow font-bold">{{ change.name || change.number }}</bdi><bdi>{{ change.state }}</bdi></RouterLink></li>
    </ul>
    <PageControl v-if="listed.length > size" v-model="page" :size="size" :total="listed.length" />
  </AppDialog>
  <RecordEditor v-if="form" v-model:open="adding" :form="form" @saved="(id) => router.push(`/records/change_request?open=change_request/${id}`)" />
  <RuleDialog v-model:open="ruling" :rule="rule" :text="t('change.whoText')" :nobody="t('change.administrators')" :send="setSettings" />
</template>
