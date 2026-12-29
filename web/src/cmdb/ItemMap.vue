<script setup lang="ts">
import { computed, nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getForm, type Form } from '../records/api'
import RecordEditor from '../records/RecordEditor.vue'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormActions from '../ui/FormActions.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import SelectInput from '../ui/SelectInput.vue'
import { arrange, box, getMap, words, type ItemMap } from './map'

// What an item depends on, and what depends on it. The drawing is for the eye;
// the list below it says the same in words.
const props = defineProps<{ id: string }>()
const emit = defineEmits<{ open: [table: string, id: string] }>()
const { t } = useI18n()
const depth = ref('3')
const found = ref<ItemMap>()
const problem = ref('')
const loading = ref(false)
const form = ref<Form>()
const adding = ref<'parent' | 'child'>()
const editing = computed({ get: () => !!adding.value, set: (is) => { if (!is) adding.value = undefined } })
const frame = useTemplateRef<HTMLElement>('frame')
let request = 0
async function load() {
  const now = ++request
  problem.value = ''
  loading.value = true
  const [map, own] = await Promise.all([getMap(props.id, Number(depth.value)), form.value ? undefined : getForm('cmdb_rel_ci')])
  if (now !== request) return
  loading.value = false
  if (own?.data) form.value = own.data
  if (!map.data) return void (problem.value = map.error?.message ?? t('error.connection'))
  found.value = map.data
  await nextTick()
  // The item itself is in sight first.
  frame.value?.querySelector('[aria-current]')?.scrollIntoView({ block: 'nearest', inline: 'center' })
}
watch([() => props.id, depth], ([id], before) => {
  if (id !== before[0]) found.value = undefined
  void load()
}, { immediate: true })

const drawing = computed(() => arrange(found.value!))
const lines = computed(() => found.value!.edges.map((e) => {
  const a = drawing.value.places.get(e.parent)!
  const b = drawing.value.places.get(e.child)!
  const y1 = a.y + box.height / 2
  const y2 = b.y + box.height / 2
  // Between columns from side to side, and inside one around it.
  const [x1, x2] = a.column < b.column ? [a.x + box.width, b.x] : a.column > b.column ? [a.x, b.x + box.width] : [a.x + box.width, b.x + box.width]
  const bend = box.across / 2
  const [c1, c2] = a.column < b.column ? [x1 + bend, x2 - bend] : a.column > b.column ? [x1 - bend, x2 + bend] : [x1 + bend, x2 + bend]
  return { id: e.sys_id, d: `M${x1} ${y1} C${c1} ${y1} ${c2} ${y2} ${x2} ${y2}` }
}))
const names = computed(() => new Map(found.value!.nodes.map((n) => [n.sys_id, n.name])))
const name = (id: string) => names.value.get(id) || t('map.unnamed')
const depths = computed(() => [1, 2, 3, 4, 5].map((n) => ({ value: String(n), label: t('map.steps', n) })))
</script>

<template>
  <FormRow>
    <FormField :label="t('map.depth')"><SelectInput v-model="depth" :options="depths" /></FormField>
    <FormActions v-if="form?.create">
      <AppButton @click="adding = 'parent'">{{ t('map.addBelow') }}</AppButton>
      <AppButton @click="adding = 'child'">{{ t('map.addAbove') }}</AppButton>
    </FormActions>
  </FormRow>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="loading" />
  <template v-if="found && !problem">
    <EmptyState v-if="found.nodes.length < 2" :title="t('map.none')" quiet />
    <template v-else>
      <p v-if="found.more" class="mb-3 font-bold">{{ t('map.more') }}</p>
      <p class="mb-3 text-muted">{{ t('map.how') }}</p>
      <div ref="frame" role="region" :aria-label="t('map.title')" tabindex="0" class="max-h-[60vh] overflow-auto rounded border border-hair p-4">
        <!-- Left is what depends on the item, in every language. -->
        <div dir="ltr" class="relative" :style="{ width: `${drawing.width}px`, height: `${drawing.height}px` }">
          <svg class="pointer-events-none absolute inset-0 overflow-visible text-muted" :width="drawing.width" :height="drawing.height" aria-hidden="true">
            <defs><marker id="map-end" viewBox="0 0 8 8" refX="8" refY="4" markerWidth="8" markerHeight="8" orient="auto"><path d="M0 0 8 4 0 8z" fill="currentColor" /></marker></defs>
            <path v-for="l in lines" :key="l.id" :d="l.d" fill="none" stroke="currentColor" stroke-width="1.5" marker-end="url(#map-end)" />
          </svg>
          <button
            v-for="n in found.nodes" :key="n.sys_id" type="button" :aria-current="n.sys_id === id || undefined" :title="name(n.sys_id)"
            class="absolute cursor-pointer rounded border bg-bg px-3 text-start hover:bg-accent-soft" :class="n.sys_id === id ? 'border-2 border-accent' : 'border-rule'"
            :style="{ left: `${drawing.places.get(n.sys_id)!.x}px`, top: `${drawing.places.get(n.sys_id)!.y}px`, width: `${box.width}px`, height: `${box.height}px` }"
            @click="n.sys_id !== id && emit('open', n.sys_class_name, n.sys_id)"
          >
            <span class="block truncate font-bold" dir="auto">{{ name(n.sys_id) }}</span>
            <span class="block truncate text-sm text-muted" dir="auto">{{ n.label }}</span>
          </button>
        </div>
      </div>
      <h3 class="mt-6 mb-2 text-lg font-bold">{{ t('map.list') }}</h3>
      <ul class="grid gap-1">
        <li v-for="e in found.edges" :key="e.sys_id" class="wrap-anywhere"><bdi>{{ name(e.parent) }}</bdi> – <span class="text-muted"><bdi>{{ words(e.type)[0] || t('map.connected') }}</bdi></span> – <bdi>{{ name(e.child) }}</bdi></li>
      </ul>
    </template>
  </template>
  <RecordEditor v-if="form" v-model:open="editing" :form="form" :given="adding && { [adding]: id }" @saved="load" />
</template>
