<script setup lang="ts">
import { nextTick, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import IconButton from '../ui/IconButton.vue'

// An ordered list whose entries open in a dialog of their own.
const props = defineProps<{ items: readonly { key: string | number; label: string; detail?: string }[]; add: string; none: string }>()
const emit = defineEmits<{ edit: [at: number]; move: [from: number, to: number]; remove: [at: number] }>()
const { t } = useI18n()
const id = useId()
/** The button that was used is gone or somewhere else. */
async function focus(...selectors: string[]) {
  await nextTick()
  const list = document.getElementById(id)
  const next = selectors.map((s) => list?.querySelector<HTMLElement>(`${s}:not(:disabled)`)).find((button) => button)
  ;(next ?? document.getElementById(`${id}-add`))?.focus()
}
function move(i: number, step: number) {
  emit('move', i, i + step)
  const row = `li:nth-child(${i + step + 1})`
  void focus(`${row} [data-step="${step}"]`, `${row} [data-step="${-step}"]`)
}
function remove(i: number) {
  emit('remove', i)
  void focus(`li:nth-child(${Math.max(1, Math.min(i + 1, props.items.length - 1))}) [data-remove]`)
}
</script>

<template>
  <p v-if="!items.length" class="mb-4 text-muted">{{ none }}</p>
  <ol :id="id" class="mb-4">
    <li v-for="(item, i) in items" :key="item.key" class="flex min-h-11 items-center gap-1 border-b border-hair">
      <span class="min-w-0 grow py-1 wrap-anywhere"><bdi>{{ item.label }}</bdi><span v-if="item.detail" class="block text-sm text-muted"><bdi>{{ item.detail }}</bdi></span></span>
      <IconButton icon="edit" :label="t('order.edit', { name: item.label })" @click="emit('edit', i)" />
      <IconButton icon="up" data-step="-1" :label="t('order.up', { name: item.label })" :disabled="i === 0" @click="move(i, -1)" />
      <IconButton icon="down" data-step="1" :label="t('order.down', { name: item.label })" :disabled="i === items.length - 1" @click="move(i, 1)" />
      <IconButton icon="trash" data-remove :label="t('order.remove', { name: item.label })" @click="remove(i)" />
    </li>
  </ol>
  <AppButton :id="`${id}-add`" @click="emit('edit', items.length)">{{ add }}</AppButton>
</template>
