<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Form } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import IconButton from '../ui/IconButton.vue'
import TextInput from '../ui/TextInput.vue'
import { setForm, type Table } from './api'
import { useSave } from './useSave'

// Arranges a table's form: sections with fields, moved with buttons so that it
// works the same with a keyboard, a screen reader and on a phone.
const props = defineProps<{ form: Form; table: Table }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [table: Table] }>()
const { t } = useI18n()
const id = useId()
const { busy, failure, reset, save } = useSave(id, [])
let next = 0
const sections = ref<{ key: number; label: string; fields: string[] }[]>([])
const before = ref('')
const state = () => JSON.stringify(sections.value.map(({ label, fields }) => [label, fields]))
const dirty = computed(() => state() !== before.value)
const known = computed(() => new Map<string, { label: string; mandatory?: boolean; hidden?: boolean }>([...props.table.fields, ...props.form.fields].map((f) => [f.name, f])))
const field = (name: string) => known.value.get(name)
const placed = computed(() => new Set(sections.value.flatMap((s) => s.fields)))
const shownFields = computed(() => new Set(props.form.fields.map((f) => f.name)))
const left = computed(() => props.form.fields.filter((f) => !placed.value.has(f.name)))
const root = () => document.getElementById(id)
watch(open, (is) => {
  if (!is) return
  reset()
  // Its own arrangement also has hidden fields and empty sections, which keep
  // their places. What was added since is only in the other one, at the end.
  const own = props.table.form
  const from = own?.sections ?? (props.form.sections.length ? props.form.sections : [{ label: '', fields: [] }])
  sections.value = from.map((s) => ({ key: next++, label: s.label, fields: [...s.fields] }))
  if (own) sections.value.at(-1)!.fields.push(...props.form.sections.flatMap((s) => s.fields).filter((name) => !placed.value.has(name)))
  before.value = state()
}, { immediate: true })

/** Moves a field one place. At the end of a section it goes to the next one. */
async function move(section: number, at: number, step: number) {
  const from = sections.value[section]!
  const to = at + step < 0 || at + step >= from.fields.length ? sections.value[section + step] : from
  if (!to) return
  const [name] = from.fields.splice(at, 1)
  to.fields.splice(to === from ? at + step : step > 0 ? 0 : to.fields.length, 0, name!)
  await nextTick()
  // The row is a new one in the other section. Stay with the field.
  const row = root()?.querySelector<HTMLElement>(`[data-field="${name}"]`)
  row?.querySelector<HTMLElement>(`[data-step="${step}"]:not(:disabled)`)?.focus()
  if (!row?.contains(document.activeElement)) row?.querySelector<HTMLElement>('button:not(:disabled)')?.focus()
}
/** The button that was used is gone. Goes on with the one that took its place. */
async function stay(buttons: string, at: number) {
  await nextTick()
  const all = [...root()?.querySelectorAll<HTMLElement>(buttons) ?? []]
  ;(all[Math.min(at, all.length - 1)] ?? root()?.querySelector<HTMLElement>('[data-add]'))?.focus()
}
const said = ref('')
function takeOff(section: number, at: number) {
  const [name] = sections.value[section]!.fields.splice(at, 1)
  said.value = `${t('form.left')}: ${field(name!)?.label}`
  void stay('[data-off]:not(:disabled)', sections.value.slice(0, section).reduce((sum, s) => sum + s.fields.length, at))
}
function putOn(name: string, at: number) {
  sections.value.at(-1)!.fields.push(name)
  said.value = ''
  void stay('[data-on]', at)
}
function removeSection(i: number) {
  const [gone] = sections.value.splice(i, 1)
  const to = sections.value[Math.max(0, i - 1)]!
  if (i) to.fields.push(...gone!.fields)
  else to.fields.unshift(...gone!.fields)
  void stay('[data-section]', i)
}
async function submit(back = false) {
  const done = await save({}, () => setForm(props.form.name, back
    ? { sections: [], hidden: [] }
    : { sections: sections.value.map(({ label, fields }) => ({ label, fields })), hidden: [...left.value.map((f) => f.name), ...(props.table.form?.hidden ?? []).filter((name) => !placed.value.has(name) && !left.value.some((f) => f.name === name))] }))
  if (!done) return
  open.value = false
  emit('saved', done)
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="t('form.arrange')">
    <form :id="id" novalidate @submit.prevent="submit()">
      <p class="mb-4 text-muted">{{ t('form.hint') }}</p>
      <section v-for="(section, i) in sections" :key="section.key" class="mb-4 rounded border border-hair p-4">
        <FormField :label="t('form.section', { number: i + 1 })" :hint="i ? undefined : t('form.sectionHint')"><TextInput v-model="section.label" dir="auto" maxlength="100" autocomplete="off" /></FormField>
        <ul>
          <li v-for="(name, at) in section.fields" :key="name" :data-field="name" class="flex min-h-11 items-center gap-1 border-t border-hair">
            <span class="min-w-0 grow wrap-anywhere"><bdi>{{ field(name)?.label ?? name }}</bdi><span v-if="field(name)?.hidden || !shownFields.has(name)" class="text-muted"> ({{ t('field.isHidden') }})</span></span>
            <IconButton icon="up" data-step="-1" :label="t('order.up', { name: field(name)?.label })" :disabled="i === 0 && at === 0" @click="move(i, at, -1)" />
            <IconButton icon="down" data-step="1" :label="t('order.down', { name: field(name)?.label })" :disabled="i === sections.length - 1 && at === section.fields.length - 1" @click="move(i, at, 1)" />
            <IconButton icon="close" data-off :label="t('form.takeOff', { name: field(name)?.label })" :disabled="field(name)?.mandatory" @click="takeOff(i, at)" />
          </li>
        </ul>
        <AppButton v-if="sections.length > 1" data-section class="mt-2" @click="removeSection(i)">{{ t('form.removeSection', { number: i + 1 }) }}</AppButton>
      </section>
      <AppButton data-add @click="sections.push({ key: next++, label: '', fields: [] })">{{ t('form.addSection') }}</AppButton>
      <section v-if="left.length" class="mt-6">
        <h3 class="mb-2 font-bold">{{ t('form.left') }}</h3>
        <ul>
          <li v-for="(f, at) in left" :key="f.name" class="flex min-h-11 items-center gap-1 border-t border-hair">
            <span class="min-w-0 grow wrap-anywhere"><bdi>{{ f.label }}</bdi></span>
            <IconButton icon="plus" data-on :label="t('form.putOn', { name: f.label })" @click="putOn(f.name, at)" />
          </li>
        </ul>
      </section>
      <p role="status" class="sr-only">{{ said }}</p>
      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="submit(true)">{{ t('form.reset') }}</AppButton>
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
