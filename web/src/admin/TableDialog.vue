<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getForm, type Form } from '../records/api'
import { useFields } from '../records/fields'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import IconButton from '../ui/IconButton.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import TabPanel from '../ui/TabPanel.vue'
import { getRules, getTable, setRules, type Own, type Rule, type Table } from './api'
import AssignmentRules from './AssignmentRules.vue'
import { useCondition } from './condition'
import FieldEditor from './FieldEditor.vue'
import FormDesigner from './FormDesigner.vue'
import RuleEditor from './RuleEditor.vue'
import TableEditor from './TableEditor.vue'

// One table: its fields, its form and who has access.
const props = defineProps<{ name?: string }>()
const tab = defineModel<string>('tab', { default: '' })
const emit = defineEmits<{ close: []; open: [table: string]; changed: [] }>()
const { t } = useI18n()
const { standard } = useFields()
const open = computed({ get: () => !!props.name, set: (is) => { if (!is) emit('close') } })
const loaded = ref<{ table: Table; form: Form; rules: Rule[] }>()
const problem = ref('')
const editing = ref(false)
const arranging = ref(false)
const ruling = ref(false)
const chosen = ref<{ field?: Own }>()
const fieldOpen = computed({ get: () => !!chosen.value, set: (is) => { if (!is) chosen.value = undefined } })
let request = 0
async function load(quiet = false) {
  const now = ++request
  if (!quiet) loaded.value = undefined
  problem.value = ''
  if (!props.name) return
  const [table, form, rules] = await Promise.all([getTable(props.name), getForm(props.name), getRules(props.name)])
  if (now !== request) return
  if (table.data && form.data && rules.data) loaded.value = { table: table.data, form: form.data, rules: rules.data.rules }
  else {
    loaded.value = undefined
    problem.value = [table, form, rules].find((r) => r.error)?.error?.message ?? t('error.text')
  }
}
/** Only tasks are given to groups and people. */
const tasks = computed(() => !!loaded.value?.form.fields.some((f) => f.name === 'assignment_group'))
const tabs = computed(() => (loaded.value ? [{ key: 'fields', label: t('table.tab.fields') }, { key: 'form', label: t('table.tab.form') }, { key: 'access', label: t('table.tab.access') }, ...(tasks.value ? [{ key: 'assignment', label: t('table.tab.assignment') }] : [])] : []))
const conditionFields = computed(() => [...(loaded.value?.form.fields ?? []), ...standard.value])
const { describe } = useCondition(() => conditionFields.value)
const labels = computed(() => new Map([...(loaded.value?.table.fields ?? []), ...(loaded.value?.form.fields ?? [])].map((f) => [f.name, f.label])))
const label = (name: string) => labels.value.get(name) ?? name
function changed() {
  emit('changed')
  void load(true)
}

const removing = ref<number>()
const asking = computed({ get: () => removing.value !== undefined, set: (is) => { if (!is) removing.value = undefined } })
const busy = ref(false)
const failure = ref('')
const stale = ref('')
watch(removing, () => (failure.value = ''))
watch(asking, (is) => { if (is) stale.value = '' })
async function removeRule() {
  if (busy.value || removing.value === undefined) return
  busy.value = true
  const { data, error, status } = await setRules(loaded.value!.table.name, loaded.value!.rules.filter((_, i) => i !== removing.value), loaded.value!.rules)
  busy.value = false
  if (status === 409) {
    // The line that was chosen may be another one by now.
    removing.value = undefined
    stale.value = error?.message ?? ''
    return void load(true)
  }
  if (!data) return void (failure.value = [error?.message ?? t('error.connection'), ...Object.values(error?.fields ?? {})].join(' '))
  removing.value = undefined
  loaded.value!.rules = data.rules
}
const words = (rule: Rule) => [rule.role ?? t('rule.everyone'), t(`rule.${rule.action}`), rule.field ? label(rule.field) : t('rule.records')].join(' – ')
// Last, because it starts at once and uses all of the above.
watch(() => props.name, () => {
  editing.value = arranging.value = ruling.value = false
  chosen.value = removing.value = undefined
  void load()
}, { immediate: true })
</script>

<template>
  <AppDialog v-model:open="open" v-model:tab="tab" large :title="loaded?.table.label ?? t('table.title')" :tabs="tabs">
    <template #title><bdi class="tracking-normal normal-case">{{ loaded?.table.label ?? t('table.title') }}</bdi></template>
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load()">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!loaded" />
    <template v-else>
      <TabPanel tab="fields">
        <div class="mb-4 flex flex-wrap items-center gap-2">
          <AppButton variant="primary" @click="chosen = {}">{{ t('field.add') }}</AppButton>
          <AppButton @click="editing = true">{{ t('table.edit') }}</AppButton>
          <span v-if="loaded.table.hidden" class="font-bold">{{ t('table.isHidden') }}</span>
        </div>
        <p v-if="loaded.table.extends" class="mb-4">{{ t('table.also') }} <button type="button" class="min-h-6 cursor-pointer font-bold text-accent underline hover:text-accent-hover" @click="emit('open', loaded.table.extends)">{{ loaded.table.extends }}</button></p>
        <EmptyState v-if="!loaded.table.fields.length" :title="t('field.none')" quiet />
        <div v-else role="region" :aria-label="t('table.tab.fields')" tabindex="0" class="overflow-x-auto rounded border border-hair">
          <table class="w-full border-collapse text-start">
            <thead><tr class="border-b border-rule bg-tag"><th v-for="name in ['field.label', 'table.name', 'field.type', 'field.notes']" :key="name" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(name) }}</th></tr></thead>
            <tbody>
              <tr v-for="f in loaded.table.fields" :key="f.name" class="border-b border-hair last:border-0 hover:bg-tag">
                <td class="min-w-32 px-3 py-1"><button type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline wrap-break-word hover:text-accent-hover" @click="chosen = { field: f }"><bdi>{{ f.label }}</bdi></button></td>
                <td class="px-3 py-1"><bdi>{{ f.name }}</bdi></td>
                <td class="px-3 py-1 whitespace-nowrap">{{ t(`type.${f.type}`) }}<template v-if="f.table">: <bdi>{{ f.table }}</bdi></template></td>
                <td class="px-3 py-1">{{ f.hidden ? t('field.isHidden') : f.mandatory ? t('field.isMandatory') : '' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </TabPanel>
      <TabPanel tab="form">
        <AppButton class="mb-4" variant="primary" @click="arranging = true">{{ t('form.arrange') }}</AppButton>
        <p v-if="!loaded.table.form" class="mb-4 text-muted">{{ t(loaded.table.extends ? 'form.fromAbove' : 'form.usual') }}</p>
        <section v-for="(section, i) in loaded.form.sections" :key="i" class="mb-4 rounded border border-hair p-4">
          <h3 v-if="section.label" class="mb-2 font-bold"><bdi>{{ section.label }}</bdi></h3>
          <ul class="grid gap-x-6 gap-y-2 sm:grid-cols-2 lg:grid-cols-3"><li v-for="name in section.fields" :key="name" class="wrap-anywhere"><bdi>{{ label(name) }}</bdi></li></ul>
        </section>
      </TabPanel>
      <TabPanel tab="access">
        <AppButton class="mb-4" variant="primary" @click="ruling = true">{{ t('rule.add') }}</AppButton>
        <p class="mb-4 text-muted">{{ t(loaded.table.extends ? 'rule.hintAbove' : 'rule.hint') }}</p>
        <div role="alert"><p v-if="stale" class="mb-4 font-bold text-accent">{{ stale }}</p></div>
        <EmptyState v-if="!loaded.rules.length" :title="t('rule.none')" quiet />
        <div v-else role="region" :aria-label="t('table.tab.access')" tabindex="0" class="overflow-x-auto rounded border border-hair">
          <table class="w-full border-collapse text-start">
            <thead><tr class="border-b border-rule bg-tag"><th v-for="name in ['rule.who', 'rule.action', 'rule.about', 'rule.condition']" :key="name" scope="col" class="h-11 px-3 text-start whitespace-nowrap">{{ t(name) }}</th><td class="w-11" /></tr></thead>
            <tbody>
              <tr v-for="(rule, i) in loaded.rules" :key="i" class="border-b border-hair last:border-0 hover:bg-tag">
                <td class="px-3 py-1"><bdi>{{ rule.role ?? t('rule.everyone') }}</bdi></td>
                <td class="px-3 py-1">{{ t(`rule.${rule.action}`) }}</td>
                <td class="px-3 py-1"><bdi>{{ rule.field ? label(rule.field) : t('rule.records') }}</bdi></td>
                <td class="min-w-40 px-3 py-1 wrap-anywhere"><bdi>{{ rule.condition ? describe(rule.condition) : '–' }}</bdi></td>
                <td class="px-1 py-1"><IconButton icon="trash" :label="t('rule.remove', { rule: words(rule) })" @click="removing = i" /></td>
              </tr>
            </tbody>
          </table>
        </div>
      </TabPanel>
      <TabPanel v-if="tasks" tab="assignment"><AssignmentRules v-if="tab === 'assignment'" :table="loaded.table" :fields="conditionFields" /></TabPanel>
      <TableEditor v-model:open="editing" :table="loaded.table" @saved="changed" />
      <FieldEditor v-model:open="fieldOpen" :table="loaded.table" :field="chosen?.field" @saved="changed" />
      <FormDesigner v-model:open="arranging" :form="loaded.form" :table="loaded.table" @saved="changed" />
      <RuleEditor v-model:open="ruling" :table="loaded.table" :rules="loaded.rules" :fields="conditionFields" @saved="loaded.rules = $event" @stale="load(true)" />
      <AppDialog v-model:open="asking" :busy="busy" :title="t('rule.removeQuestion')">
        <p v-if="removing !== undefined" class="wrap-anywhere"><bdi>{{ words(loaded.rules[removing]!) }}</bdi></p>
        <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
        <template #footer="{ close }">
          <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
          <AppButton variant="danger" :aria-busy="busy" @click="removeRule">{{ t(busy ? 'state.deleting' : 'action.delete') }}</AppButton>
        </template>
      </AppDialog>
    </template>
  </AppDialog>
</template>
