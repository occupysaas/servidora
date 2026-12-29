<script setup lang="ts">
import { computed, useTemplateRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from './AppButton.vue'

// Which part of a long list is shown, with buttons to go on and back.
const props = defineProps<{ size: number; total: number }>()
/** The first page is 1. */
const page = defineModel<number>({ required: true })
const { t, n } = useI18n()
const first = computed(() => (page.value - 1) * props.size + 1)
// On the first and last page, the button that was used can't be used any more.
const root = useTemplateRef<HTMLElement>('root')
let used = false
watch(page, () => {
  if (used && !root.value?.querySelector('button:focus:not(:disabled)')) root.value?.querySelector<HTMLElement>('button:not(:disabled)')?.focus()
  used = false
}, { flush: 'post' })
function go(step: number) {
  used = true
  page.value += step
}
const last = computed(() => Math.min(page.value * props.size, props.total))
</script>

<template>
  <nav ref="root" :aria-label="t('pages.label')" class="flex flex-wrap items-center gap-2 py-3">
    <p role="status" class="grow text-muted">{{ t('pages.shown', { first: n(first), last: n(last), total: n(total) }) }}</p>
    <template v-if="total > size">
      <AppButton :disabled="page <= 1" @click="go(-1)">{{ t('pages.previous') }}</AppButton>
      <AppButton :disabled="last >= total" @click="go(1)">{{ t('pages.next') }}</AppButton>
    </template>
  </nav>
</template>
