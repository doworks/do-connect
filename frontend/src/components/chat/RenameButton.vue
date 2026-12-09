<script setup lang="ts">
import { Pencil } from 'lucide-vue-next'
import type { Contact } from '@/stores/contacts'
import { useContactActions } from '@/composables/useContactActions'

// The pencil beside an open chat's name: one click to rename it.
defineProps<{ contact: Contact }>()
const { openRename, canRename } = useContactActions()
</script>

<template>
  <button
    v-if="canRename"
    type="button"
    class="shrink-0 h-6 w-6 -ml-1 inline-flex items-center justify-center rounded text-white/40 hover:text-white hover:bg-white/[0.08] light:text-gray-400 light:hover:text-gray-900 light:hover:bg-gray-100"
    :title="$t('chat.renameChatTitle')"
    :aria-label="$t('chat.renameChatTitle')"
    data-test="rename-pencil"
    @click="openRename(contact)"
  >
    <Pencil class="h-3.5 w-3.5" />
  </button>
</template>
