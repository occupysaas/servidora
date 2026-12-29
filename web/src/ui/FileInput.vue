<script setup lang="ts">
import { inject } from 'vue'
import { controlClass, fieldKey } from './field'

defineProps<{ accept?: string; disabled?: boolean }>()
const emit = defineEmits<{ choose: [file: File | undefined] }>()
const field = inject(fieldKey)
</script>

<template>
  <input
    :id="field?.id"
    type="file"
    :accept="accept"
    :disabled="disabled"
    :aria-describedby="field?.describedBy.value"
    :aria-invalid="field?.invalid.value || undefined"
    :class="[controlClass, field?.invalid.value ? 'border-accent' : 'border-rule']"
    class="cursor-pointer py-2 file:me-3 file:cursor-pointer file:border-0 file:bg-transparent file:font-bold file:text-accent"
    @change="emit('choose', ($event.target as HTMLInputElement).files?.[0])"
  />
</template>
