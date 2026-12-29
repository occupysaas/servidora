<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useSessionStore } from '../stores/session'
import EmptyState from '../ui/EmptyState.vue'
import PageHeader from '../ui/PageHeader.vue'
const { t } = useI18n()
const session = useSessionStore()
const target = computed(() => (session.status === 'signedIn' && !session.user?.staff ? '/portal' : '/'))
</script>

<template>
  <PageHeader :title="t('notFound.title')" />
  <EmptyState :title="t('notFound.text')">
    <RouterLink :to="target" class="text-accent underline hover:text-accent-hover">{{ t('notFound.home') }}</RouterLink>
  </EmptyState>
</template>
