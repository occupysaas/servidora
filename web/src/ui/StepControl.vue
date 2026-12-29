<script setup lang="ts">
import { onUpdated, ref, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from './AppButton.vue'

// Buttons for a list that only knows where the next older part starts. The
// model is that place, and undefined for the newest part. Keep this on the page
// while loading and after an error, because it knows the way back.
const props = defineProps<{ /** Where the older part starts, if there is one. */ older?: number; /** While the next part loads, nothing can be chosen. */ busy?: boolean }>()
const before = defineModel<number>()
const { t } = useI18n()
const earlier = ref<(number | undefined)[]>([])
const root = useTemplateRef<HTMLElement>('root')

let used = false
function go(older: boolean) {
  if (props.busy) return
  used = true
  if (older) {
    earlier.value.push(before.value)
    before.value = props.older
  } else before.value = earlier.value.pop()
}
// The button that was used can become unusable, now or when the answer comes.
onUpdated(() => {
  const at = document.activeElement
  if (used && (!at || at === document.body || (root.value?.contains(at) && at.matches(':disabled')))) root.value?.querySelector<HTMLElement>('button:not(:disabled)')?.focus()
})
</script>

<template>
  <nav v-if="older !== undefined || earlier.length" ref="root" :aria-label="t('pages.label')" class="flex flex-wrap justify-end gap-2 py-3">
    <AppButton :disabled="!earlier.length" @click="go(false)">{{ t('pages.newer') }}</AppButton>
    <AppButton :disabled="older === undefined" @click="go(true)">{{ t('pages.older') }}</AppButton>
  </nav>
</template>
