<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import RecordInput from '../records/RecordInput.vue'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import FormField from '../ui/FormField.vue'
import IconButton from '../ui/IconButton.vue'
import { sendRequest } from './api'
import { toSend } from '../catalog/answers'
import { useBasketStore, type Entry } from './basket'

// Sends everything in the basket as one request.
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ sent: [id: string]; edit: [entry: Entry] }>()
const { t } = useI18n()
const id = useId()
const basket = useBasketStore()
const session = useSessionStore()
const person = ref('')
const busy = ref(false)
const failure = ref('')
const problems = ref<Record<number, string[]>>({})
watch(open, (is) => {
  if (!is) return
  person.value = session.user?.id ?? ''
  failure.value = ''
  problems.value = {}
}, { immediate: true })
async function remove(at: number) {
  basket.remove(basket.entries[at]!.key)
  await nextTick()
  const left = document.querySelectorAll<HTMLElement>(`#${CSS.escape(id)} [data-remove]`)
  ;(left[Math.min(at, left.length - 1)] ?? document.querySelector<HTMLElement>(`#${CSS.escape(id)}-close`))?.focus()
}
function change(entry: Entry) {
  open.value = false
  emit('edit', entry)
}
async function send() {
  if (busy.value || !basket.entries.length) return
  busy.value = true
  const { data, error } = await sendRequest(basket.entries.map(({ item, questions, answers }) => ({ item, answers: toSend(questions, answers) })), person.value)
  busy.value = false
  if (data) {
    basket.empty()
    open.value = false
    return emit('sent', data.id)
  }
  failure.value = [error?.message ?? t('error.connection'), error?.fields?.for, error?.fields?.items].filter((text) => text).join(' ')
  const wrong: Record<number, string[]> = {}
  for (const [where, text] of Object.entries(error?.fields ?? {})) {
    const [, at, name] = /^items\.(\d+)\.(?:answers\.)?(.+)$/.exec(where) ?? []
    const entry = basket.entries[Number(at)]
    if (entry && name) {
      const label = entry.questions.find((q) => q.name === name)?.label
      ;(wrong[entry.key] ??= []).push(label ? `${label}: ${text}` : text)
    }
  }
  problems.value = wrong
}
</script>

<template>
  <AppDialog v-model:open="open" :busy="busy" :title="t('basket.title')">
    <div :id="id">
      <p v-if="!basket.entries.length" class="text-muted">{{ t('basket.none') }}</p>
      <template v-else>
        <FormField :label="t('request.for')"><RecordInput v-if="open" v-model="person" table="sys_user" :name="session.user?.name" /></FormField>
        <ul>
          <li v-for="(entry, i) in basket.entries" :key="entry.key" class="flex min-h-11 items-center gap-2 border-b border-hair">
            <span class="min-w-0 grow py-1 wrap-anywhere"><bdi>{{ entry.name }}</bdi><span v-for="text in problems[entry.key]" :key="text" class="block text-sm font-bold text-accent">{{ text }}</span></span>
            <IconButton icon="edit" :label="t('order.edit', { name: entry.name })" @click="change(entry)" />
            <IconButton icon="trash" data-remove :label="t('order.remove', { name: entry.name })" @click="remove(i)" />
          </li>
        </ul>
      </template>
      <div role="alert"><p v-if="failure" class="mt-4 font-bold text-accent">{{ failure }}</p></div>
    </div>
    <template #footer="{ close }">
      <AppButton :id="`${id}-close`" @click="close">{{ t('action.close') }}</AppButton>
      <AppButton v-if="basket.entries.length" variant="primary" :aria-busy="busy" @click="send">{{ t(busy ? 'request.sending' : 'request.send') }}</AppButton>
    </template>
  </AppDialog>
</template>
