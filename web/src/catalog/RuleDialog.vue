<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSave } from '../admin/useSave'
import { setRule, type Rule } from '../approvals/api'
import RecordInput from '../records/RecordInput.vue'
import AppButton from '../ui/AppButton.vue'
import AppDialog from '../ui/AppDialog.vue'
import CheckBox from '../ui/CheckBox.vue'
import FormField from '../ui/FormField.vue'
import SelectInput from '../ui/SelectInput.vue'
import type { Item } from './api'

// Chooses who has to approve an item before its tasks open.
const props = defineProps<{ item: Item }>()
const open = defineModel<boolean>('open', { required: true })
const emit = defineEmits<{ saved: [now: { approval?: Rule }] }>()
const { t } = useI18n()
const id = useId()
const { busy, problems, failure, reset, save } = useSave(id, ['id'])
interface Form { who: Rule['who'] | ''; id: string; everyone: boolean }
const begin = (): Form => ({ who: props.item.approval?.who ?? '', id: props.item.approval?.id ?? '', everyone: props.item.approval?.everyone ?? false })
const form = ref(begin())
const dirty = computed(() => JSON.stringify(form.value) !== JSON.stringify(begin()))
const options = computed(() => [
  { value: '', label: t('approval.nobody') },
  { value: 'manager', label: t('approval.manager') },
  { value: 'person', label: t('approval.person') },
  { value: 'group', label: t('approval.group') },
])
const who = computed({
  get: () => form.value.who,
  set: (now) => (form.value = now === begin().who ? begin() : { who: now, id: '', everyone: false }),
})
const grouped = computed(() => form.value.who === 'group' || (form.value.who === 'manager' && !!form.value.id))
watch(open, (is) => {
  if (!is) return
  form.value = begin()
  reset()
}, { immediate: true })
async function submit() {
  const { who, id: chosen, everyone } = form.value
  const rule = who ? { who, ...(chosen ? { id: chosen } : {}), ...(grouped.value && everyone ? { everyone } : {}) } : null
  const now = await save({ id: who && who !== 'manager' && !chosen ? t('record.missing') : '' }, () => setRule(props.item.id, rule))
  if (!now) return
  open.value = false
  emit('saved', { approval: now.approval ?? undefined })
}
</script>

<template>
  <AppDialog v-model:open="open" :dirty="dirty" :busy="busy" :title="t('approval.who')">
    <p class="mb-4 text-muted">{{ t('approval.whoText') }}</p>
    <form :id="id" novalidate @submit.prevent="submit">
      <FormField :label="t('approval.approver')"><SelectInput :model-value="who" :options="options" @update:model-value="who = $event as Form['who']" /></FormField>
      <FormField v-if="open && form.who" :key="form.who" :label="t(form.who === 'manager' ? 'approval.fallback' : form.who === 'person' ? 'approval.person' : 'approval.group')" :hint="form.who === 'manager' ? t('approval.fallbackHint') : ''" :error="problems.id">
        <RecordInput v-model="form.id" :table="form.who === 'person' ? 'sys_user' : 'sys_user_group'" :name="form.who === item.approval?.who ? item.approval.name : undefined" clearable />
      </FormField>
      <CheckBox v-if="grouped" v-model="form.everyone" :label="t('approval.everyone')" :hint="t('approval.everyoneHint')" />
      <div role="alert"><p v-if="failure" class="mt-2 font-bold text-accent">{{ failure }}</p></div>
    </form>
    <template #footer="{ close }">
      <AppButton @click="close">{{ t('action.cancel') }}</AppButton>
      <AppButton type="submit" :form="id" variant="primary" :aria-busy="busy">{{ t(busy ? 'state.saving' : 'action.save') }}</AppButton>
    </template>
  </AppDialog>
</template>
