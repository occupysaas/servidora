<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import { setRule } from '../approvals/api'
import RuleDialog from '../approvals/RuleDialog.vue'
import { sendRequest } from '../requests/api'
import { useBasketStore, type Entry } from '../requests/basket'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { carry, start, toSend, wrong, type Answers } from './answers'
import { getItem, type Item } from './api'
import QuestionForm from './QuestionForm.vue'
import QuestionsDialog from './QuestionsDialog.vue'
import StepsDialog from './StepsDialog.vue'

// One item with what it asks. Someone sends it, or collects more in the basket.
const props = defineProps<{ id?: string; /** What someone has in the basket already and changes now. */ entry?: Entry; portal?: boolean }>()
const emit = defineEmits<{ close: []; sent: [id: string]; /** An entry of the basket was changed. */ kept: [] }>()
const { t } = useI18n()
const open = computed({ get: () => !!props.id, set: (is) => { if (!is) emit('close') } })
const item = ref<Item>()
const problem = ref('')
const answers = ref<Answers>({})
const begun = ref<Answers>({})
const arranging = ref(false)
const planning = ref(false)
const ruling = ref(false)
const id = useId()
const basket = useBasketStore()
const problems = ref<Record<string, string>>({})
const failure = ref('')
const busy = ref(false)
const dirty = computed(() => !!item.value && JSON.stringify(answers.value) !== JSON.stringify(begun.value))
let asked = 0
async function load() {
  const now = ++asked
  item.value = undefined
  problem.value = ''
  arranging.value = planning.value = ruling.value = busy.value = false
  problems.value = {}
  failure.value = ''
  if (!props.id) return
  const { data, error } = await getItem(props.id)
  if (now !== asked) return
  begun.value = data ? (props.entry?.item === data.id ? carry(props.entry.questions, data.questions, props.entry.answers) : start(data.questions)) : {}
  answers.value = { ...begun.value }
  item.value = data
  problem.value = data ? '' : error?.message ?? t('error.text')
}
watch(() => props.id, load, { immediate: true })
/** Someone else changed the questions. The next look at them shows theirs. */
async function refresh() {
  const now = asked
  const { data } = await getItem(props.id!)
  if (!data || now !== asked) return
  changed(data)
  item.value = { ...item.value!, steps: data.steps, stepsRevision: data.stepsRevision }
}
/** Whether the answers can be sent. */
function fine() {
  failure.value = ''
  problems.value = Object.fromEntries(item.value!.questions.flatMap((q) => {
    const why = wrong(q, answers.value[q.name])
    return why ? [[q.name, t(why[0], why[1] ?? {})]] : []
  }))
  if (!Object.keys(problems.value).length) return true
  void focusError(`#${CSS.escape(id)}`)
  return false
}
async function done() {
  begun.value = { ...answers.value } // nothing is left to lose
  await nextTick()
}
async function collect() {
  if (busy.value || !fine()) return
  const { id, name, questions } = item.value!
  basket.put({ item: id, name, questions, answers: { ...answers.value } }, props.entry?.key)
  await done()
  if (props.entry) emit('kept')
  else emit('close')
}
async function send() {
  if (busy.value || !fine()) return
  const now = asked
  busy.value = true
  const { data, error } = await sendRequest([{ item: item.value!.id, answers: toSend(item.value!.questions, answers.value) }])
  if (now !== asked) return
  busy.value = false
  if (data) {
    await done()
    return emit('sent', data.id)
  }
  const names = new Set(item.value!.questions.map((q) => q.name))
  const all = Object.entries(error?.fields ?? {}).map(([where, text]) => [where.replace('items.0.answers.', ''), text] as const)
  problems.value = Object.fromEntries(all.filter(([name]) => names.has(name)))
  const others = all.filter(([name]) => !names.has(name)).map(([, text]) => text)
  failure.value = others.length ? others.join(' ') : Object.keys(problems.value).length ? '' : error?.message ?? t('error.connection')
  void focusError(`#${CSS.escape(id)}`)
}
/** What belongs to the item was changed here or by someone else. */
function changed(now: Pick<Item, 'questions' | 'revision'>) {
  answers.value = carry(item.value!.questions, now.questions, answers.value)
  begun.value = carry(item.value!.questions, now.questions, begun.value)
  item.value = { ...item.value!, questions: now.questions, revision: now.revision }
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="item?.name ?? t('catalog.item')">
    <template #title><bdi class="tracking-normal normal-case">{{ item?.name ?? t('catalog.item') }}</bdi></template>
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!item" />
    <template v-else>
      <div v-if="item.manage && !portal" class="mb-4 flex flex-wrap gap-2">
        <AppButton @click="arranging = true">{{ t('question.arrange') }}</AppButton>
        <AppButton @click="planning = true">{{ t('step.arrange') }}</AppButton>
        <AppButton @click="ruling = true">{{ t('approval.arrange') }}</AppButton>
        <AppButton :to="`/records/sc_cat_item?open=sc_cat_item/${item.id}`">{{ t('catalog.editItem') }}</AppButton>
      </div>
      <p v-if="item.shortDescription" class="mb-2 font-bold wrap-anywhere" dir="auto">{{ item.shortDescription }}</p>
      <p v-if="item.description" class="mb-6 wrap-anywhere whitespace-pre-wrap" dir="auto">{{ item.description }}</p>
      <form :id="id" novalidate @submit.prevent="entry ? collect() : send()"><QuestionForm v-model="answers" :questions="item.questions" :problems="problems" /></form>
      <p v-if="!item.questions.length" class="text-muted">{{ t('question.none') }}</p>
      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
      <QuestionsDialog v-if="!portal" v-model:open="arranging" :item="item" @saved="changed" @stale="refresh" />
      <StepsDialog v-if="item.manage && !portal" v-model:open="planning" :item="item" @saved="item = { ...item, ...$event }" @stale="refresh" />
      <RuleDialog v-if="item.manage && !portal" v-model:open="ruling" :rule="item.approval" :text="t('approval.whoText')" :nobody="t('approval.nobody')" :send="(rule) => setRule(item!.id, rule)" @saved="item = { ...item, approval: $event }" />
    </template>
    <template v-if="item && !problem" #footer>
      <AppButton :variant="entry ? 'primary' : 'secondary'" @click="collect">{{ t(entry ? 'action.save' : 'basket.add') }}</AppButton>
      <AppButton v-if="!entry" type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'request.sending' : 'request.send') }}</AppButton>
    </template>
  </AppDialog>
</template>
