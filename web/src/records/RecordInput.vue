<script setup lang="ts">
import { onMounted, ref } from 'vue'
import SearchInput from '../ui/SearchInput.vue'
import type { Choice } from '../ui/search'
import { findRecords, getActions } from './api'

// Chooses a record of a table by its name. The model is its ID.
const props = defineProps<{ table: string; /** The name of the record that is chosen at the start. */ name?: string; clearable?: boolean }>()
const model = defineModel<string>({ default: '' })
const start = ref<Choice[]>([])
const search = findRecords(props.table)
onMounted(async () => {
  const value = model.value
  if (!value) return
  // Without a name, the person may not be able to read the record any more.
  start.value = [{ value, label: props.name ?? '…' }]
  if (props.name === undefined) start.value = [{ value, label: (await getActions(props.table, value)).data?.title ?? value }]
})
</script>

<template>
  <SearchInput v-model="model" :options="start" :search="search" :clearable="clearable" />
</template>
