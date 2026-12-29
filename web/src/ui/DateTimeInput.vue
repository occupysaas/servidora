<script setup lang="ts">
import { inject } from 'vue'
import { controlClass, fieldKey } from './field'

// A date and a time, such as 2027-01-31T09:00. The browser says nothing while only
// part of it is filled in, so the model is "incomplete" then. Otherwise a missing
// time would look like an empty field and clear the value.
const incomplete = 'incomplete'
const model = defineModel<string>({ default: '' })
const field = inject(fieldKey)
const read = (el: HTMLInputElement) => (el.validity.badInput ? incomplete : el.value)
let last = ''

// Compared with what it was, so that nothing changes just because the browser
// can't show the value.
function update(event: Event) {
  const now = read(event.target as HTMLInputElement)
  if (now === last) return
  last = model.value = now
}
</script>

<template>
  <input
    :id="field?.id"
    type="datetime-local"
    max="9999-12-31T23:59"
    autocomplete="off"
    :value="model === incomplete ? '' : model"
    :aria-describedby="field?.describedBy.value"
    :aria-invalid="field?.invalid.value || undefined"
    :class="[controlClass, field?.invalid.value ? 'border-accent' : 'border-rule']"
    @focus="last = read($event.target as HTMLInputElement)"
    @input="update"
    @keyup="update"
    @blur="update"
  />
</template>
