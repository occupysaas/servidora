<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { RouterLink } from 'vue-router'
import type { AggregateResult, AggregateRow, ChartType } from './api'
import { ageBucketMessageKey, buildDonutSegments, buildLineGeometry, formatMetric, formatShare, recordsLink } from './format'

const props = defineProps<{
  result: AggregateResult
  chartType: ChartType
  title?: string
}>()

const { t, locale } = useI18n()

function rowLabel(row: AggregateRow): string {
  const ageKey = ageBucketMessageKey(props.result.bucket, row.key)
  if (ageKey) return t(ageKey)
  return row.label || t('reports.emptyValue')
}

const displayRows = computed(() =>
  props.result.rows.map((row) => ({
    ...row,
    displayLabel: rowLabel(row),
    to: row.drillQuery ? recordsLink(props.result.table, row.drillQuery) : undefined,
  })),
)

const maxValue = computed(() => {
  if (props.result.aggregate === 'percent') return 100
  return Math.max(1, ...props.result.rows.map((r) => Math.abs(r.value)))
})

const lineGeom = computed(() => buildLineGeometry(
  displayRows.value.map((r) => ({ ...r, label: r.displayLabel })),
  props.result.aggregate,
))

const donutSegments = computed(() => buildDonutSegments(
  displayRows.value.map((r) => ({ ...r, label: r.displayLabel })),
))

const xLabelIndices = computed(() => {
  const n = lineGeom.value.points.length
  if (n <= 5) return new Set(Array.from({ length: n }, (_, i) => i))
  const step = Math.ceil((n - 1) / 4)
  const set = new Set<number>([0, n - 1])
  for (let i = step; i < n - 1; i += step) set.add(i)
  return set
})

const summaryText = computed(() => formatMetric(props.result.summaryValue, props.result.aggregate, locale.value))
const effectiveType = computed<ChartType>(() => {
  if (!props.result.groupBy && props.chartType !== 'table') return 'number'
  // Parts of a whole can't be negative, and nothing has no parts.
  if (props.chartType === 'donut' && displayRows.value.length && !donutSegments.value.length) return 'table'
  return props.chartType
})
</script>

<template>
  <div v-if="effectiveType === 'number'" class="flex flex-col gap-2 py-2">
    <p class="text-4xl font-bold tracking-tight tabular-nums">{{ summaryText }}</p>
    <p class="text-sm text-muted">
      <template v-if="result.aggregate === 'percent'">
        {{ t('reports.matchedOfTotal', { matched: result.totalMatched ?? 0, total: result.totalRecords }) }}
      </template>
      <template v-else>
        {{ t('reports.recordsCount', { count: result.totalRecords }) }}
      </template>
    </p>
    <div class="pt-1">
      <RouterLink
        :to="recordsLink(result.table, result.baseQuery)"
        class="inline-flex min-h-8 items-center text-sm font-bold text-accent underline hover:text-accent-hover"
      >
        {{ t('reports.viewRecords') }}
      </RouterLink>
    </div>
  </div>

  <p v-else-if="!displayRows.length" class="py-4 text-sm text-muted">{{ t('reports.noData') }}</p>

  <ul v-else-if="effectiveType === 'bar'" class="grid gap-3">
    <li v-for="row in displayRows" :key="`${row.key}:${row.displayLabel}`" class="grid gap-1">
      <div class="flex flex-wrap items-baseline justify-between gap-2 text-sm">
        <component
          :is="row.to ? RouterLink : 'span'"
          :to="row.to"
          :class="row.to && 'underline decoration-hair underline-offset-2 hover:text-accent hover:decoration-accent'"
          class="inline-flex min-h-7 items-center font-bold text-ink wrap-anywhere"
        >
          <bdi>{{ row.displayLabel }}</bdi>
        </component>
        <span class="shrink-0 tabular-nums text-muted">
          <strong class="text-ink">{{ formatMetric(row.value, result.aggregate, locale) }}</strong>
          <template v-if="result.aggregate === 'percent'">
            ({{ row.matched ?? 0 }}/{{ row.count }})
          </template>
          <template v-else>
            ({{ formatShare(row.share, locale) }})
          </template>
        </span>
      </div>
      <div class="h-3 w-full overflow-hidden rounded border border-hair bg-tag" aria-hidden="true">
        <div
          class="h-full transition-all"
          :class="row.value < 0 ? 'bg-muted' : result.aggregate === 'percent' ? 'bg-selected-rule' : 'bg-accent'"
          :style="{ width: `${row.value && Math.max(2, Math.min(100, Math.round((Math.abs(row.value) / maxValue) * 100)))}%` }"
        />
      </div>
    </li>
  </ul>

  <div v-else-if="effectiveType === 'line'" class="grid gap-3">
    <div dir="ltr" class="w-full">
      <svg
        :viewBox="`0 0 ${lineGeom.width} ${lineGeom.height}`"
        role="img"
        :aria-label="t('reports.chartAria', { title: title || result.tableLabel, count: result.totalRecords })"
        class="h-auto w-full overflow-visible"
      >
        <g v-for="tick in lineGeom.ticks" :key="tick.y">
          <line
            :x1="lineGeom.padLeft"
            :x2="lineGeom.width - lineGeom.padRight"
            :y1="tick.y"
            :y2="tick.y"
            stroke="var(--hair)"
            stroke-width="1"
          />
          <text
            :x="lineGeom.padLeft - 8"
            :y="tick.y + 4"
            text-anchor="end"
            fill="var(--muted)"
            font-size="11"
          >{{ formatMetric(tick.value, result.aggregate, locale) }}</text>
        </g>
        <path v-if="lineGeom.areaPath" :d="lineGeom.areaPath" fill="var(--accent)" opacity="0.12" />
        <polyline
          v-if="lineGeom.polyline"
          :points="lineGeom.polyline"
          fill="none"
          stroke="var(--accent)"
          stroke-width="2.5"
          stroke-linejoin="round"
          stroke-linecap="round"
        />
        <g v-for="(pt, idx) in lineGeom.points" :key="`${pt.label}-${idx}`">
          <circle :cx="pt.x" :cy="pt.y" r="4" fill="var(--accent)" stroke="var(--bg)" stroke-width="1.5">
            <title>{{ `${pt.label}: ${formatMetric(pt.value, result.aggregate, locale)}` }}</title>
          </circle>
          <text
            v-if="xLabelIndices.has(idx)"
            :x="pt.x"
            :y="lineGeom.height - 6"
            text-anchor="middle"
            fill="var(--muted)"
            font-size="11"
          >{{ pt.label }}</text>
        </g>
      </svg>
    </div>
    <p class="text-xs text-muted">
      {{ t('reports.recordsCount', { count: result.totalRecords }) }}
    </p>
  </div>

  <div v-else-if="effectiveType === 'donut'" class="grid items-center gap-4 sm:grid-cols-[9rem_1fr]">
    <div dir="ltr" class="mx-auto w-36 shrink-0">
      <svg
        viewBox="0 0 120 120"
        role="img"
        :aria-label="t('reports.chartAria', { title: title || result.tableLabel, count: result.totalRecords })"
        class="h-36 w-36"
      >
        <circle cx="60" cy="60" r="42" fill="none" stroke="var(--tag)" stroke-width="16" />
        <circle
          v-for="seg in donutSegments"
          :key="`${seg.key}:${seg.label}`"
          cx="60"
          cy="60"
          r="42"
          fill="none"
          :stroke="seg.color"
          stroke-width="16"
          :stroke-dasharray="seg.dashArray"
          :stroke-dashoffset="seg.dashOffset"
          transform="rotate(-90 60 60)"
        >
          <title>{{ `${seg.label}: ${formatMetric(seg.value, result.aggregate, locale)} (${formatShare(seg.share, locale)})` }}</title>
        </circle>
        <text x="60" y="58" text-anchor="middle" fill="var(--ink)" font-size="16" font-weight="700">{{ summaryText }}</text>
        <text x="60" y="73" text-anchor="middle" fill="var(--muted)" font-size="10">{{ t('reports.totalShort') }}</text>
      </svg>
    </div>
    <ul class="grid gap-1.5 text-sm">
      <li v-for="(seg, idx) in donutSegments" :key="`${seg.key}:${idx}`" class="flex items-center justify-between gap-2">
        <span class="flex min-w-0 items-center gap-2">
          <span class="size-3 shrink-0 rounded-full border border-hair" :style="{ background: seg.color }" aria-hidden="true" />
          <component
            :is="seg.drillQuery ? RouterLink : 'span'"
            :to="seg.drillQuery ? recordsLink(result.table, seg.drillQuery) : undefined"
            :class="seg.drillQuery && 'underline decoration-hair underline-offset-2 hover:text-accent hover:decoration-accent'"
            class="inline-flex min-h-7 items-center font-bold text-ink wrap-anywhere"
          >
            <bdi>{{ seg.label }}</bdi>
          </component>
        </span>
        <span class="shrink-0 tabular-nums text-muted">
          <strong class="text-ink">{{ formatMetric(seg.value, result.aggregate, locale) }}</strong>
          ({{ formatShare(seg.share, locale) }})
        </span>
      </li>
    </ul>
  </div>

  <div v-else role="region" :aria-label="title || result.tableLabel" tabindex="0" class="overflow-x-auto rounded border border-hair">
    <table class="w-full border-collapse text-start text-sm">
      <thead>
        <tr class="border-b border-rule bg-tag">
          <th scope="col" class="h-10 px-3 text-start whitespace-nowrap">{{ result.groupByLabel || t('reports.group') }}</th>
          <th v-if="result.aggregate === 'percent'" scope="col" class="h-10 px-3 text-end whitespace-nowrap">{{ t('reports.matched') }}</th>
          <th scope="col" class="h-10 px-3 text-end whitespace-nowrap">{{ t('reports.records') }}</th>
          <th v-if="result.aggregate !== 'count'" scope="col" class="h-10 px-3 text-end whitespace-nowrap">{{ result.metricLabel || t('reports.value') }}</th>
          <th scope="col" class="h-10 px-3 text-end whitespace-nowrap">{{ t('reports.share') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="row in displayRows" :key="`${row.key}:${row.displayLabel}`" class="border-b border-hair last:border-0 hover:bg-tag">
          <td class="px-3 py-1.5">
            <component
              :is="row.to ? RouterLink : 'span'"
              :to="row.to"
              :class="row.to && 'text-accent underline hover:text-accent-hover'"
              class="inline-flex min-h-7 items-center font-bold wrap-anywhere"
            >
              <bdi>{{ row.displayLabel }}</bdi>
            </component>
          </td>
          <td v-if="result.aggregate === 'percent'" class="px-3 py-1.5 text-end tabular-nums">{{ row.matched ?? 0 }}</td>
          <td class="px-3 py-1.5 text-end tabular-nums">{{ row.count }}</td>
          <td v-if="result.aggregate !== 'count'" class="px-3 py-1.5 text-end font-bold tabular-nums">{{ formatMetric(row.value, result.aggregate, locale) }}</td>
          <td class="px-3 py-1.5 text-end tabular-nums text-muted">{{ formatShare(row.share, locale) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
