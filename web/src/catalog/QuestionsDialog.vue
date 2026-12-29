<script setup lang="ts">
import { computed, nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import IconButton from '../ui/IconButton.vue'
import { setQuestions, type Item, type Question } from './api'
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
async function focus(selector: string) {
  await nextTick()
  const row = document.getElementById(id)
  ;(row?.querySelector<HTMLElement>(`${selector}:not(:disabled)`) ?? document.getElementById(`${id}-add`))?.focus()
}
function move(i: number, step: number) {
  const [q] = list.value.splice(i, 1)
  list.value.splice(i + step, 0, q!)
  void focus(`li:nth-child(${i + step + 1}) [data-step="${step}"]`)
}
function remove(i: number) {
  list.value.splice(i, 1)
  void focus(`li:nth-child(${Math.min(i + 1, list.value.length)}) [data-remove]`)
}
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
    <p v-if="!list.length" class="mb-4 text-muted">{{ t('question.none') }}</p>
    <ol :id="id" class="mb-4">
      <li v-for="(q, i) in list" :key="q.name" class="flex min-h-11 items-center gap-1 border-b border-hair">
        <span class="min-w-0 grow py-1 wrap-anywhere"><bdi>{{ q.label }}</bdi> <span class="block text-sm text-muted">{{ t(`type.${q.type}`) }}<template v-if="q.mandatory">, {{ t('question.mandatory') }}</template></span></span>
        <IconButton icon="edit" :label="t('question.editOne', { name: q.label })" @click="edit(i)" />
        <IconButton icon="up" data-step="-1" :label="t('order.up', { name: q.label })" :disabled="i === 0" @click="move(i, -1)" />
        <IconButton icon="down" data-step="1" :label="t('order.down', { name: q.label })" :disabled="i === list.length - 1" @click="move(i, 1)" />
        <IconButton icon="trash" data-remove :label="t('question.remove', { name: q.label })" @click="remove(i)" />
      </li>
    </ol>
    <AppButton :id="`${id}-add`" @click="edit(list.length)">{{ t('question.add') }}</AppButton>
    <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    <QuestionEditor v-model:open="editorOpen" :question="list[at]" :taken="list.map((q) => q.name)" :tables="!!session.user?.administrator" @done="done" />
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" :aria-busy="busy" @click="submit">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
