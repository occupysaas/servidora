<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import { setQuestions, type Item, type Question } from './api'
import EditList from './EditList.vue'
import QuestionEditor from './QuestionEditor.vue'

// The questions of an item, in order. All of them are saved together.
const props = defineProps<{ item: Item }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [now: Pick<Item, 'questions' | 'revision'>]; stale: [] }>()
const { t } = useI18n()
const session = useSessionStore()
const id = useId()
const { busy, failure, reset, save } = useSave(id, [])
const list = ref<Question[]>([])
let seen = 0
const dirty = computed(() => JSON.stringify(list.value) !== JSON.stringify(props.item.questions))
const editing = ref<number>()
const editorOpen = computed({ get: () => editing.value !== undefined, set: (is) => { if (!is) editing.value = undefined } })
watch(open, (is) => {
  if (!is) return
  reset()
  seen = props.item.revision
  list.value = [...props.item.questions]
}, { immediate: true })
const at = ref(0)
function edit(i: number) {
  at.value = editing.value = i
}
const done = (question: Question) => (list.value[at.value] = question)
const rows = computed(() => list.value.map((q) => ({ key: q.name, label: q.label, detail: t(`type.${q.type}`) + (q.mandatory ? `, ${t('question.mandatory')}` : '') })))
const move = (from: number, to: number) => list.value.splice(to, 0, ...list.value.splice(from, 1))
async function submit() {
  const answer = await save({}, async () => {
    const reply = await setQuestions(props.item.id, list.value, seen)
    if (reply.status === 409) emit('stale')
    return reply
  })
  if (!answer) return
  open.value = false
  emit('saved', answer)
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="t('question.title')">
    <div :id="id"><EditList :items="rows" :add="t('question.add')" :none="t('question.none')" @edit="edit" @move="move" @remove="list.splice($event, 1)" /></div>
    <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    <QuestionEditor v-model:open="editorOpen" :question="list[at]" :taken="list.map((q) => q.name)" :tables="!!session.user?.administrator" @done="done" />
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" :aria-busy="busy" @click="submit">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
