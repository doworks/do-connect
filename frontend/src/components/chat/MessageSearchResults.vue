<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { CornerUpRight, MessageSquareText } from 'lucide-vue-next'
import { messagesService, type MessageSearchResult } from '@/services/api'
import { useContactsStore, type Contact } from '@/stores/contacts'
import { contactTitle } from '@/lib/chatDisplay'

// Under the chat list while searching: messages that contain the search text,
// newest first. Clicking one opens its chat at that message.
const { t, locale } = useI18n()
const router = useRouter()
const contactsStore = useContactsStore()

const MIN_LENGTH = 2
const query = computed(() => contactsStore.searchQuery.trim())
// undefined: still looking; [] : nothing found.
const results = ref<MessageSearchResult[] | undefined>(undefined)
const hasMore = ref(false)
const failed = ref(false)
let timer: ReturnType<typeof setTimeout> | null = null
let latest = 0

watch(query, (q) => {
  if (timer) clearTimeout(timer)
  latest++
  if (q.length < MIN_LENGTH) {
    results.value = undefined
    return
  }
  results.value = undefined
  failed.value = false
  const ask = latest
  timer = setTimeout(async () => {
    try {
      const response = await messagesService.search(q)
      if (ask !== latest) return
      results.value = response.data.data.results || []
      hasMore.value = !!response.data.data.has_more
    } catch {
      if (ask !== latest) return
      results.value = []
      failed.value = true
    }
  }, 300)
}, { immediate: true })

onBeforeUnmount(() => { if (timer) clearTimeout(timer) })

const show = computed(() => query.value.length >= MIN_LENGTH)

function escapeHtml(text: string) {
  return text.replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]!))
}

// Arabic letter forms people type interchangeably, as the server folds them.
function fold(text: string) {
  return text.toLowerCase().replace(/[أإآٱ]/g, 'ا').replace(/ة/g, 'ه').replace(/ى/g, 'ي')
}

// The snippet with the searched text marked, compared the way the server does.
function highlighted(snippet: string) {
  const at = fold(snippet).indexOf(fold(query.value))
  if (at < 0) return escapeHtml(snippet)
  const end = at + query.value.length
  return escapeHtml(snippet.slice(0, at))
    + '<mark class="rounded-sm bg-amber-400/30 text-inherit light:bg-amber-200">' + escapeHtml(snippet.slice(at, end)) + '</mark>'
    + escapeHtml(snippet.slice(end))
}

function when(value: string) {
  const at = new Date(value)
  const today = new Date()
  if (at.toDateString() === today.toDateString()) return at.toLocaleTimeString(locale.value, { hour: 'numeric', minute: '2-digit' })
  const sameYear = at.getFullYear() === today.getFullYear()
  return at.toLocaleDateString(locale.value, sameYear ? { day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' })
}

// The chat's name as the list shows it (without the reply-language prefix).
function resultTitle(result: MessageSearchResult) {
  return contactTitle({ name: result.contact_name, phone_number: result.phone_number } as Contact)
}

function open(result: MessageSearchResult) {
  router.push({ path: `/chat/${result.contact_id}`, query: { m: result.message_id } })
}
</script>

<template>
  <div v-if="show" class="border-t border-white/[0.08] light:border-gray-200 mt-1 pt-1" data-test="message-search">
    <p class="px-3 py-1.5 text-[11px] font-semibold uppercase tracking-wide text-white/40 light:text-gray-500 flex items-center gap-1.5">
      <MessageSquareText class="h-3 w-3" />{{ t('chat.searchMessages') }}
    </p>

    <!-- Waiting: the size of a few results, so nothing jumps. -->
    <div v-if="results === undefined" class="px-3 space-y-3 py-1" data-test="message-search-waiting">
      <div v-for="i in 3" :key="i" class="space-y-1.5">
        <div class="h-3 w-1/2 rounded bg-white/[0.06] light:bg-gray-100 animate-pulse" />
        <div class="h-3 w-full rounded bg-white/[0.06] light:bg-gray-100 animate-pulse" />
      </div>
    </div>

    <p v-else-if="results.length === 0" class="px-3 py-2 text-xs text-white/40 light:text-gray-500" data-test="message-search-empty">
      {{ failed ? t('chat.searchMessagesFailed') : t('chat.searchMessagesNone') }}
    </p>

    <template v-else>
      <button
        v-for="result in results"
        :key="result.message_id"
        type="button"
        data-test="message-search-result"
        class="w-full text-left px-3 py-2 hover:bg-white/[0.04] light:hover:bg-gray-50 transition-colors"
        @click="open(result)"
      >
        <div class="flex items-center justify-between gap-2">
          <span class="text-[13px] font-medium truncate text-white light:text-gray-900" dir="auto">{{ resultTitle(result) }}</span>
          <span class="shrink-0 text-[11px] text-white/40 light:text-gray-500">{{ when(result.created_at) }}</span>
        </div>
        <p class="text-xs text-white/60 light:text-gray-600 line-clamp-2" dir="auto">
          <CornerUpRight v-if="result.direction === 'outgoing'" class="inline h-3 w-3 -mt-0.5 me-0.5 text-white/40 light:text-gray-400" :aria-label="t('chat.searchSentByStaff')" />
          <span v-html="highlighted(result.snippet)" />
        </p>
      </button>
      <p v-if="hasMore" class="px-3 py-2 text-[11px] text-white/40 light:text-gray-500">{{ t('chat.searchMessagesMore') }}</p>
    </template>
  </div>
</template>
