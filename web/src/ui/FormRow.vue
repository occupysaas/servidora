<script setup lang="ts">
// Puts fields and buttons side by side. Every item shares three lines: label,
// control and message. So a button sits level with its inputs whatever the
// labels, hints and errors do, and also after wrapping on a phone.
// Use FormField and FormActions inside it, never your own alignment.
// The editor toolbar has an accessible label but no visible label or message.
defineProps<{ toolbar?: boolean }>()
</script>

<template>
  <div :class="toolbar ? 'form-toolbar flex flex-wrap items-start gap-1 [&>.form-item>label]:sr-only' : 'form-row'" data-form-row>
    <slot />
  </div>
</template>
