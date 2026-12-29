<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import { setSteps, type Item, type Step } from './api'
import EditList from './EditList.vue'
import StepEditor from './StepEditor.vue'

// The tasks that an item brings, in order. All of them are saved together.
const props = defineProps<{ item: Item }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [now: { steps: Step[]; stepsRevision: number }]; stale: [] }>()
const { t } = useI18n()
const id = useId()
const { busy, failure, reset, save } = useSave(id, [])
let next = 0
const list = ref<{ key: number; step: Step }[]>([])
let seen = 0
const steps = computed(() => list.value.map(({ step }) => step))
const dirty = computed(() => JSON.stringify(steps.value) !== JSON.stringify(props.item.steps ?? []))
watch(open, (is) => {
  if (!is) return
  reset()
  seen = props.item.stepsRevision ?? 0
  list.value = (props.item.steps ?? []).map((step) => ({ key: next++, step }))
}, { immediate: true })
const at = ref(0)
const editing = ref(false)
function edit(i: number) {
  at.value = i
  editing.value = true
}
const done = (step: Step) => (list.value[at.value] = { key: list.value[at.value]?.key ?? next++, step })
const move = (from: number, to: number) => list.value.splice(to, 0, ...list.value.splice(from, 1))
async function submit() {
  const answer = await save({}, async () => {
    const reply = await setSteps(props.item.id, steps.value, seen)
    if (reply.status === 409) emit('stale')
    return reply
  })
  if (!answer) return
  open.value = false
  emit('saved', { steps: answer.steps, stepsRevision: answer.revision })
}
</script>

<template>
  <AppDialog v-model:open="open" wide :dirty="dirty" :busy="busy" :title="t('step.title')">
    <p class="mb-4 text-muted">{{ t('step.text') }}</p>
    <div :id="id"><EditList :items="list.map(({ key, step }) => ({ key, label: step.shortDescription, detail: step.groupName }))" :add="t('step.add')" :none="t('step.none')" @edit="edit" @move="move" @remove="list.splice($event, 1)" /></div>
    <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    <StepEditor v-model:open="editing" :step="list[at]?.step" @done="done" />
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" :aria-busy="busy" @click="submit">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
