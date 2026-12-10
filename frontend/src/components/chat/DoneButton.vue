<script setup lang="ts">
import { ref } from 'vue'
import { AlarmClock, CheckCheck, Loader2, RotateCcw } from 'lucide-vue-next'
import { Button } from '@/components/ui/button'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { Contact } from '@/stores/contacts'
import { useContactActions } from '@/composables/useContactActions'

// In the chat header: Done (off the to-do lists until the patient writes
// again) and "Remind me", or Reopen once the chat is done.
const props = defineProps<{ contact: Contact }>()
const { markDone, reopen, openRemind } = useContactActions()
const busy = ref(false)

async function run(action: () => Promise<boolean>) {
  if (busy.value) return
  busy.value = true
  await action()
  busy.value = false
}

const ghost = 'h-8 w-8 text-white/50 hover:text-white hover:bg-white/[0.08] light:text-gray-500 light:hover:text-gray-900 light:hover:bg-gray-100'
</script>

<template>
  <Tooltip v-if="props.contact.done_at">
    <TooltipTrigger as-child>
      <Button
        variant="ghost"
        size="sm"
        data-test="header-reopen"
        class="h-8 px-2 gap-1.5 text-xs shrink-0 text-emerald-400 bg-emerald-500/10 hover:bg-emerald-500/20 hover:text-emerald-300 light:text-emerald-700 light:bg-emerald-50 light:hover:bg-emerald-100"
        :aria-label="$t('chat.reopen')"
        :disabled="busy"
        @click="run(() => reopen(props.contact))"
      >
        <Loader2 v-if="busy" class="h-3.5 w-3.5 animate-spin" />
        <RotateCcw v-else class="h-3.5 w-3.5" />
        <span class="hidden xl:inline">{{ $t('chat.reopen') }}</span>
      </Button>
    </TooltipTrigger>
    <TooltipContent>{{ $t('chat.reopenHelp') }}</TooltipContent>
  </Tooltip>
  <template v-else>
    <Tooltip>
      <TooltipTrigger as-child>
        <Button variant="ghost" size="icon" data-test="header-done" :aria-label="$t('chat.markDone')" :class="ghost" :disabled="busy" @click="run(() => markDone(props.contact))">
          <Loader2 v-if="busy" class="h-4 w-4 animate-spin" />
          <CheckCheck v-else class="h-4 w-4" />
        </Button>
      </TooltipTrigger>
      <TooltipContent>{{ $t('chat.markDoneHelp') }}</TooltipContent>
    </Tooltip>
    <!-- Narrower screens keep the name readable: "Remind me" is in the ⋮ menu too. -->
    <Tooltip>
      <TooltipTrigger as-child>
        <Button variant="ghost" size="icon" data-test="header-remind" class="hidden xl:inline-flex" :aria-label="$t('chat.remindMe')" :class="ghost" @click="openRemind(props.contact)">
          <AlarmClock class="h-4 w-4" />
        </Button>
      </TooltipTrigger>
      <TooltipContent>{{ $t('chat.remindMe') }}</TooltipContent>
    </Tooltip>
  </template>
</template>
