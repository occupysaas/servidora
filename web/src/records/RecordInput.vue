<script setup lang="ts">
import { ref, watch } from 'vue'
import SearchInput from '../ui/SearchInput.vue'
import type { Choice } from '../ui/search'
import { findRecords, getActions } from './api'

// Chooses a record of a table by its name. The model is its ID.
const props = defineProps<{ table: string; /** The name of the record that is chosen at the start. */ name?: string; clearable?: boolean }>()
const model = defineModel<string>({ default: '' })
const start = ref<Choice[]>([])
const search = findRecords(props.table)
// Dialogs have their fields before they open, and fill them in then.
let chosen = ''
watch([model, () => props.name], async ([value, name]) => {
  if (!value || value === chosen) return
  // Without a name, the person may not be able to read the record any more.
  start.value = [{ value, label: name || '…' }]
  if (name) return
  const { data } = await getActions(props.table, value)
  if (model.value === value) start.value = [{ value, label: data?.title || value }]
}, { immediate: true })
</script>

<template>
  <SearchInput v-model="model" :options="start" :search="search" :clearable="clearable" @choose="chosen = $event.value" />
</template>
