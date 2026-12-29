<script setup lang="ts">
import { nextTick, ref, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Field } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import IconButton from '../ui/IconButton.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { getAssignmentRules, setAssignmentRules, type AssignmentRule, type Table } from './api'
import AssignmentRuleEditor from './AssignmentRuleEditor.vue'
import { useCondition } from './condition'

// Who gets the tasks of a table that nobody has. The first rule that fits counts,
// so their order matters.
const props = defineProps<{ table: Table; fields: readonly Field[] }>()
const { t } = useI18n()
const { describe } = useCondition(() => props.fields)
const loaded = ref<{ rules: AssignmentRule[]; names: Record<string, string> }>()
const problem = ref('')
const failure = ref('')
const busy = ref(false)
const editing = ref(false)
const at = ref<number>()
const list = useTemplateRef<HTMLElement>('list')
async function load() {
  loaded.value = undefined
  problem.value = ''
  const name = props.table.name
  const { data, error } = await getAssignmentRules(name)
  if (name !== props.table.name) return
  loaded.value = data
  if (!data) problem.value = error?.message ?? t('error.connection')
}
watch(() => props.table.name, load, { immediate: true })

function edit(i?: number) {
  failure.value = ''
  at.value = i
  editing.value = true
}
/** Someone else changed them. The lines may be other ones by now. */
async function stale(message: string) {
  editing.value = false
  await load()
  failure.value = message
}
async function move(from: number, to: number) {
  if (busy.value) return
  failure.value = ''
  const rules = [...loaded.value!.rules]
  rules.splice(to, 0, ...rules.splice(from, 1))
  busy.value = true
  const { data, error, status } = await setAssignmentRules(props.table.name, rules, loaded.value!.rules)
  busy.value = false
  if (status === 409) return stale(error?.message ?? '')
  if (!data) return void (failure.value = [error?.message ?? t('error.connection'), ...Object.values(error?.fields ?? {})].join(' '))
  loaded.value = data
  await nextTick()
  // The tab can be gone by now.
  const buttons = [...(list.value?.children[to]?.querySelectorAll<HTMLButtonElement>('[data-move]') ?? [])]
  const same = buttons.find((b) => b.dataset.move === (to < from ? 'up' : 'down'))
  ;(same?.disabled ? buttons.find((b) => !b.disabled) : same)?.focus()
}
const name = (id: string) => loaded.value!.names[id] ?? t('assign.deleted')
const who = (r: AssignmentRule) => [r.group, r.person].filter((id) => !!id).map((id) => name(id!)).join(' – ')
</script>

<template>
  <AppButton class="mb-4" variant="primary" :disabled="!loaded || busy" @click="edit()">{{ t('assign.add') }}</AppButton>
  <p class="mb-4 text-muted">{{ t(table.extends ? 'assign.hintAbove' : 'assign.hint') }}</p>
  <div role="alert"><p v-if="failure" class="mb-4 font-bold text-accent">{{ failure }}</p></div>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!loaded" />
  <EmptyState v-else-if="!loaded.rules.length" :title="t('assign.none')" quiet />
  <ol v-else ref="list" class="grid gap-2">
    <li v-for="(rule, i) in loaded.rules" :key="i" class="flex flex-wrap items-center gap-x-4 gap-y-1 rounded border border-hair p-3">
      <div class="min-w-48 grow basis-0">
        <button type="button" class="min-h-9 cursor-pointer text-start font-bold text-accent underline wrap-anywhere hover:text-accent-hover disabled:cursor-not-allowed disabled:opacity-40" :disabled="busy" @click="edit(i)"><bdi>{{ rule.name }}</bdi></button>
        <span v-if="!rule.active" class="ms-2 font-bold">{{ t('assign.off') }}</span>
        <p class="wrap-anywhere"><span class="text-muted">{{ t('assign.to') }}</span> <bdi>{{ who(rule) }}</bdi></p>
        <p class="wrap-anywhere"><template v-if="rule.condition"><span class="text-muted">{{ t('rule.condition') }}:</span> <bdi>{{ describe(rule.condition) }}</bdi></template><template v-else>{{ t('assign.always') }}</template></p>
      </div>
      <div class="flex">
        <IconButton icon="up" data-move="up" :label="t('order.up', { name: rule.name })" :disabled="i === 0" @click="move(i, i - 1)" />
        <IconButton icon="down" data-move="down" :label="t('order.down', { name: rule.name })" :disabled="i === loaded.rules.length - 1" @click="move(i, i + 1)" />
      </div>
    </li>
  </ol>
  <AssignmentRuleEditor v-if="loaded" v-model:open="editing" :table="table" :rules="loaded.rules" :names="loaded.names" :at="at" :fields="fields" @saved="loaded = $event" @stale="stale" />
</template>
