<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import EmptyState from '../ui/EmptyState.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import { carry, start, type Answers } from './answers'
import { getItem, type Item } from './api'
import QuestionForm from './QuestionForm.vue'
import QuestionsDialog from './QuestionsDialog.vue'

// One item with what it asks. Q2 adds sending the request.
const props = defineProps<{ id?: string }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const open = computed({ get: () => !!props.id, set: (is) => { if (!is) emit('close') } })
const item = ref<Item>()
const problem = ref('')
const answers = ref<Answers>({})
const arranging = ref(false)
const dirty = computed(() => !!item.value && JSON.stringify(answers.value) !== JSON.stringify(start(item.value.questions)))
let asked = 0
async function load() {
  const now = ++asked
  item.value = undefined
  problem.value = ''
  arranging.value = false
  if (!props.id) return
  const { data, error } = await getItem(props.id)
  if (now !== asked) return
  answers.value = start(data?.questions ?? [])
  item.value = data
  problem.value = data ? '' : error?.message ?? t('error.text')
}
watch(() => props.id, load, { immediate: true })
/** Someone else changed the questions. The next look at them shows theirs. */
async function refresh() {
  const now = asked
  const { data } = await getItem(props.id!)
  if (data && now === asked) changed(data)
}
function changed(now: Pick<Item, 'questions' | 'revision'>) {
  answers.value = carry(item.value!.questions, now.questions, answers.value)
  item.value = { ...item.value!, questions: now.questions, revision: now.revision }
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :title="item?.name ?? t('catalog.item')">
    <template #title><bdi class="tracking-normal normal-case">{{ item?.name ?? t('catalog.item') }}</bdi></template>
    <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
    <LoadingSpinner v-else-if="!item" />
    <template v-else>
      <div v-if="item.manage" class="mb-4 flex flex-wrap gap-2">
        <AppButton @click="arranging = true">{{ t('question.arrange') }}</AppButton>
        <AppButton :to="`/records/sc_cat_item?open=sc_cat_item/${item.id}`">{{ t('catalog.editItem') }}</AppButton>
      </div>
      <p v-if="item.shortDescription" class="mb-2 font-bold wrap-anywhere" dir="auto">{{ item.shortDescription }}</p>
      <p v-if="item.description" class="mb-6 wrap-anywhere whitespace-pre-wrap" dir="auto">{{ item.description }}</p>
      <form novalidate @submit.prevent><QuestionForm v-model="answers" :questions="item.questions" /></form>
      <p v-if="!item.questions.length" class="text-muted">{{ t('question.none') }}</p>
      <QuestionsDialog v-model:open="arranging" :item="item" @saved="changed" @stale="refresh" />
    </template>
  </AppDialog>
</template>
