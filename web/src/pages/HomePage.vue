<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { collator, lower } from '../i18n'
import { getTables } from '../records/api'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import TextInput from '../ui/TextInput.vue'

const size = 60
const { t } = useI18n()
const tables = ref<{ name: string; label: string }[]>()
const failed = ref(false)
const text = ref('')
const page = ref(1)
const found = computed(() => (tables.value ?? [])
  .filter(({ name, label }) => lower(label).includes(lower(text.value.trim())) || name.includes(lower(text.value.trim())))
  .sort((a, b) => collator.value.compare(a.label, b.label)))
const shown = computed(() => found.value.slice((page.value - 1) * size, page.value * size))

async function load() {
  failed.value = false
  const { data } = await getTables()
  tables.value = data?.tables
  failed.value = !data
}
onMounted(load)
</script>

<template>
  <PageHeader :title="t('home.welcome')" />
  <EmptyState v-if="failed" :title="t('error.title')" :text="t('error.text')"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!tables" />
  <EmptyState v-else-if="!tables.length" :title="t('home.empty')" :text="t('home.emptyText')" />
  <template v-else>
    <FormField class="max-w-sm" :label="t('home.find')"><TextInput v-model="text" type="search" autocomplete="off" @update:model-value="page = 1" /></FormField>
    <p v-if="!found.length" role="status">{{ t('picker.none') }}</p>
    <template v-else>
      <ul class="grid gap-2 sm:grid-cols-2 xl:grid-cols-3">
        <li v-for="table in shown" :key="table.name">
          <RouterLink :to="`/records/${table.name}`" class="flex min-h-11 items-center rounded border border-hair px-4 py-2 font-bold wrap-anywhere hover:border-rule hover:bg-tag"><bdi>{{ table.label }}</bdi></RouterLink>
        </li>
      </ul>
      <PageControl v-if="found.length > size" v-model="page" :size="size" :total="found.length" />
    </template>
  </template>
</template>
