<script setup lang="ts">
import { AlarmClock, MailWarning, Pencil, Pin, PinOff, UserCheck } from 'lucide-vue-next'
import { DropdownMenuItem } from '@/components/ui/dropdown-menu'
import { useAuthStore } from '@/stores/auth'
import type { Contact } from '@/stores/contacts'
import { useContactActions } from '@/composables/useContactActions'

// Extra entries in the chat header's options menu.
defineProps<{ contact: Contact }>()
defineEmits<{ assignToMe: [] }>()

const authStore = useAuthStore()
const { markContactUnread, togglePin, openRename, canRename, openRemind } = useContactActions()
</script>

<template>
  <DropdownMenuItem
    v-if="contact.assigned_user_id !== authStore.user?.id"
    @click="$emit('assignToMe')"
  >
    <UserCheck class="mr-2 h-4 w-4" />
    <span>{{ $t('chat.assignToMe') }}</span>
  </DropdownMenuItem>
  <DropdownMenuItem @click="markContactUnread(contact)">
    <MailWarning class="mr-2 h-4 w-4" />
    <span>{{ $t('chat.markAsUnread') }}</span>
  </DropdownMenuItem>
  <DropdownMenuItem data-test="header-pin" @click="togglePin(contact)">
    <PinOff v-if="contact.pinned" class="mr-2 h-4 w-4" />
    <Pin v-else class="mr-2 h-4 w-4" />
    <span>{{ contact.pinned ? $t('chat.unpinChat') : $t('chat.pinChat') }}</span>
  </DropdownMenuItem>
  <DropdownMenuItem v-if="canRename" data-test="header-rename" @click="openRename(contact)">
    <Pencil class="mr-2 h-4 w-4" />
    <span>{{ $t('chat.renameChat') }}</span>
  </DropdownMenuItem>
  <DropdownMenuItem v-if="!contact.done_at" data-test="header-menu-remind" @click="openRemind(contact)">
    <AlarmClock class="mr-2 h-4 w-4" />
    <span>{{ $t('chat.remindMe') }}…</span>
  </DropdownMenuItem>
</template>
