<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { focusError } from '../app/focus'
import { useSessionStore } from '../stores/session'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import TextInput from '../ui/TextInput.vue'
import { saveList, type SavedList } from './api'

// Gives the filter, order and columns that are shown a name. With `list`, they
// replace those of that list.
const props = defineProps<{ table: string; list?: SavedList; query: string; columns: string[] }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [list: SavedList] }>()
const { t } = useI18n()
// Several of these dialogs can be on a page, and each button names its form.
const id = useId()
const session = useSessionStore()
const name = ref('')
const shared = ref(false)
const problem = ref('')
const failure = ref('')
const busy = ref(false)
const dirty = computed(() => name.value !== (props.list?.name ?? '') || shared.value !== !!props.list?.shared)
watch(open, (is) => {
  if (!is) return
  name.value = props.list?.name ?? ''
  shared.value = !!props.list?.shared
  problem.value = failure.value = ''
}, { immediate: true })
async function save() {
  if (busy.value) return
  failure.value = ''
  problem.value = name.value.trim() ? '' : t('record.missing')
  if (problem.value) return focusError(`#${id}`)
  busy.value = true
  const { data, error } = await saveList(props.table, { id: props.list?.id, name: name.value, query: props.query, columns: props.columns, shared: shared.value })
  busy.value = false
  if (data) {
    open.value = false
    emit('saved', data)
    return
  }
  const { name: wrong, ...others } = error?.fields ?? {}
  problem.value = wrong ?? ''
  if (!wrong) failure.value = [error?.message ?? t('error.connection'), ...Object.values(others)].join(' ')
  void focusError(`#${id}`)
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t(list ? 'list.change' : 'list.save')">
    <form :id="id" novalidate @submit.prevent="save">
      <p class="mb-4 text-muted">{{ t('list.hint') }}</p>
      <FormField :label="t('list.name')" :error="problem"><TextInput v-model="name" dir="auto" maxlength="100" autocomplete="off" /></FormField>
      <CheckBox v-if="session.user?.administrator" v-model="shared" :label="t('list.shared')" :hint="t('list.sharedHint')" />
      <div role="alert"><p v-if="failure" class="font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
