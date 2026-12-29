<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import type { Field } from './api'

const most = 20
const props = defineProps<{ fields: readonly Field[]; columns: readonly string[] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ apply: [columns: string[]] }>()
const { t } = useI18n()
/** In the order in which they were chosen, which is the order in the list. */
const chosen = ref<string[]>([])
watch(open, (is) => { if (is) chosen.value = [...props.columns] }, { immediate: true })
const toggle = (name: string, on: boolean) => (chosen.value = on ? [...chosen.value, name] : chosen.value.filter((c) => c !== name))
function apply() {
  open.value = false
  emit('apply', chosen.value)
}
</script>

<template>
  <AppDialog v-model:open="open" wide :title="t('columns.title')">
    <p class="mb-2 text-muted">{{ t('columns.hint', { max: most }) }}</p>
    <div class="grid gap-x-6 sm:grid-cols-2">
      <CheckBox v-for="f in fields" :key="f.name" :label="f.label" :model-value="chosen.includes(f.name)"
        :disabled="chosen.includes(f.name) ? chosen.length === 1 : chosen.length >= most" @update:model-value="toggle(f.name, $event)"><bdi>{{ f.label }}</bdi></CheckBox>
    </div>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton variant="primary" @click="apply">{{ t('filter.apply') }}</AppButton>
    </template>
  </AppDialog>
</template>
