<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter, type LocationQueryRaw } from 'vue-router'
import { useBasketStore } from '../requests/basket'
import BasketDialog from '../requests/BasketDialog.vue'
import AppButton from '../ui/AppButton.vue'
import EmptyState from '../ui/EmptyState.vue'
import FormField from '../ui/FormField.vue'
import FormRow from '../ui/FormRow.vue'
import LoadingSpinner from '../ui/LoadingSpinner.vue'
import PageControl from '../ui/PageControl.vue'
import PageHeader from '../ui/PageHeader.vue'
import SelectInput from '../ui/SelectInput.vue'
import TextInput from '../ui/TextInput.vue'
import { getCatalog, type Catalog } from './api'
import ItemDialog from './ItemDialog.vue'

// What people can ask for. The address has the category, the page and the item.
const size = 60
const { t, n } = useI18n()
const route = useRoute()
const router = useRouter()
const one = (name: string) => (typeof route.query[name] === 'string' ? route.query[name] : '')
const change = (query: LocationQueryRaw) => void router.push({ query: { ...route.query, ...query } })
const basket = useBasketStore()
const sending = ref(false)
const entry = computed(() => basket.entries.find((e) => String(e.key) === one('entry') && e.item === one('item')))
/** Back to the basket, where the change began. */
function kept() {
  change({ item: undefined, entry: undefined })
  sending.value = true
}
const show = (id: string) => void router.push({ path: '/requests', query: { open: id } })
const text = ref('')
const category = computed({ get: () => one('category'), set: (id) => change({ category: id || undefined, page: undefined }) })
const page = computed({ get: () => Math.max(1, Math.trunc(Number(one('page'))) || 1), set: (n) => change({ page: n > 1 ? n : undefined }) })
const found = ref<Catalog>()
const problem = ref('')
const loading = ref(false)
let running: AbortController | undefined
async function load() {
  running?.abort()
  const { signal } = (running = new AbortController())
  problem.value = ''
  loading.value = true
  const { data, error } = await getCatalog(text.value.trim(), category.value, (page.value - 1) * size, signal)
  if (signal.aborted) return
  loading.value = false
  if (data) found.value = data
  else problem.value = error?.message ?? t('error.text')
}
watch([category, page], load, { immediate: true })
let timer: ReturnType<typeof setTimeout> | undefined
watch(text, () => {
  clearTimeout(timer)
  timer = setTimeout(() => (page.value === 1 ? void load() : (page.value = 1)), 200)
})
onBeforeUnmount(() => {
  clearTimeout(timer)
  running?.abort()
})
const categories = computed(() => [{ value: '', label: t('catalog.all') }, ...(found.value?.categories ?? []).map((c) => ({ value: c.id, label: c.name }))])
const about = computed(() => found.value?.categories.find((c) => c.id === category.value)?.description)
</script>

<template>
  <PageHeader :title="t('catalog.title')">
    <AppButton v-if="basket.entries.length" variant="primary" @click="sending = true">{{ t('basket.open', { count: n(basket.entries.length) }) }}</AppButton>
    <template v-if="found?.manage">
      <AppButton to="/records/sc_category">{{ t('catalog.categories') }}</AppButton>
      <AppButton to="/records/sc_cat_item">{{ t('catalog.manage') }}</AppButton>
    </template>
  </PageHeader>
  <FormRow class="max-w-2xl">
    <FormField :label="t('catalog.find')"><TextInput v-model="text" type="search" autocomplete="off" maxlength="200" /></FormField>
    <FormField :label="t('catalog.category')"><SelectInput v-model="category" :options="categories" /></FormField>
  </FormRow>
  <p v-if="about" class="mb-4 max-w-prose text-muted wrap-anywhere" dir="auto">{{ about }}</p>
  <EmptyState v-if="problem" :title="t('error.title')" :text="problem"><AppButton @click="load">{{ t('error.retry') }}</AppButton></EmptyState>
  <LoadingSpinner v-else-if="!found" />
  <EmptyState v-else-if="!found.items.length" :title="t('catalog.none')" :text="found.manage && !text && !category ? t('catalog.noneManage') : undefined" />
  <div v-else :aria-busy="loading">
    <ul class="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
      <li v-for="item in found.items" :key="item.id">
        <button type="button" class="grid h-full w-full cursor-pointer content-start gap-1 rounded border border-hair p-4 text-start wrap-anywhere hover:border-rule hover:bg-tag" @click="change({ item: item.id })">
          <span class="text-lg font-bold"><bdi>{{ item.name }}</bdi></span>
          <span v-if="item.shortDescription"><bdi>{{ item.shortDescription }}</bdi></span>
          <span v-if="item.category && !category" class="text-sm text-muted"><bdi>{{ item.category }}</bdi></span>
        </button>
      </li>
    </ul>
    <PageControl v-model="page" :size="size" :total="found.total" />
  </div>
  <ItemDialog :id="one('item') || undefined" :entry="entry" @close="change({ item: undefined, entry: undefined })" @sent="show" @kept="kept" />
  <BasketDialog v-model:open="sending" @sent="show" @edit="change({ item: $event.item, entry: $event.key })" />
</template>
