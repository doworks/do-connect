<script setup lang="ts">
import { TagBadge } from '@/components/ui/tag-badge'
import { useTagsStore } from '@/stores/tags'
import type { Contact } from '@/stores/contacts'
import { contactLanguage, firstName } from '@/lib/chatDisplay'
import { formatRemindAt } from '@/lib/remind'
import { AlarmClock, CheckCheck } from 'lucide-vue-next'

// Beside the name in the chat header: the language to reply in and the first
// few tags (the language tags show as the chip instead).
defineProps<{ contact: Contact }>()

const tagsStore = useTagsStore()
</script>

<template>
  <span
    v-if="contact.done_at"
    data-test="header-done-chip"
    class="shrink-0 inline-flex items-center gap-1 h-4 px-1.5 rounded-full text-[10px] font-medium bg-emerald-500/15 text-emerald-400 light:bg-emerald-100 light:text-emerald-700"
    :title="contact.done_by ? $t('chat.doneBy', { name: contact.done_by }) : $t('chat.done')"
  >
    <template v-if="contact.remind_at"><AlarmClock class="h-2.5 w-2.5" />{{ formatRemindAt(contact.remind_at, $i18n.locale) }}</template>
    <template v-else><CheckCheck class="h-2.5 w-2.5" />{{ $t('chat.done') }}<span v-if="contact.done_by" class="opacity-70">· {{ firstName(contact.done_by) }}</span></template>
  </span>
  <span
    v-if="contactLanguage(contact)"
    :class="[
      'shrink-0 h-4 px-1 rounded text-[9px] leading-4 font-bold tracking-wide',
      contactLanguage(contact) === 'AR'
        ? 'bg-violet-500/20 text-violet-300 light:bg-violet-100 light:text-violet-700'
        : 'bg-sky-500/20 text-sky-300 light:bg-sky-100 light:text-sky-700'
    ]"
    :title="$t('chat.replyLanguage')"
  >{{ contactLanguage(contact) }}</span>
  <TagBadge
    v-for="tagName in (contact.tags || []).filter(t => t !== 'Arabic' && t !== 'English').slice(0, 3)"
    :key="tagName"
    :color="tagsStore.getTagByName(tagName)?.color"
    class="text-[10px] h-4 shrink-0 whitespace-nowrap"
  >{{ tagName }}</TagBadge>
</template>
