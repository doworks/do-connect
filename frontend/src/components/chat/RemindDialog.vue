<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { AlarmClock, Loader2 } from 'lucide-vue-next'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { contactTitle } from '@/lib/chatDisplay'
import { formatRemindAt, remindPresets, toLocalInput, type RemindPreset } from '@/lib/remind'
import { useContactActions } from '@/composables/useContactActions'

// "Remind me": marks the chat done and brings it back, unread, at the time
// picked. One click for the usual times, or any date and time.
const { t, locale } = useI18n()
const { remindTarget, openRemind, markDone } = useContactActions()

const contact = computed(() => remindTarget.value)
const presets = ref<RemindPreset[]>([])
const custom = ref('')
const saving = ref('')

watch(contact, (value) => {
  if (!value) return
  presets.value = remindPresets()
  custom.value = toLocalInput(presets.value[1].at)
  saving.value = ''
})

const customAt = computed(() => (custom.value ? new Date(custom.value) : null))
const customValid = computed(() => !!customAt.value && !Number.isNaN(customAt.value.getTime()) && customAt.value.getTime() > Date.now())

async function remind(key: string, at: Date) {
  if (!contact.value || saving.value) return
  saving.value = key
  if (await markDone(contact.value, at)) openRemind(null)
  saving.value = ''
}

function presetLabel(preset: RemindPreset) {
  return t(`chat.remind_${preset.key}`)
}
</script>

<template>
  <Dialog :open="!!contact" @update:open="(open) => { if (!open) openRemind(null) }">
    <DialogContent class="sm:max-w-sm" data-test="remind-dialog">
      <DialogHeader>
        <DialogTitle class="flex items-center gap-2">
          <AlarmClock class="h-4 w-4 text-amber-500" />{{ $t('chat.remindTitle') }}
        </DialogTitle>
        <DialogDescription>
          {{ $t('chat.remindHelp', { name: contact ? contactTitle(contact) : '' }) }}
        </DialogDescription>
      </DialogHeader>

      <div class="grid gap-1.5">
        <button
          v-for="preset in presets"
          :key="preset.key"
          type="button"
          :data-test="`remind-${preset.key}`"
          :disabled="!!saving"
          class="flex items-center justify-between gap-3 rounded-md border px-3 py-2 text-sm text-left transition-colors border-white/[0.1] hover:bg-white/[0.06] light:border-gray-200 light:hover:bg-gray-50 disabled:opacity-60"
          @click="remind(preset.key, preset.at)"
        >
          <span class="font-medium">{{ presetLabel(preset) }}</span>
          <span class="flex items-center gap-1.5 text-xs text-white/50 light:text-gray-500">
            <Loader2 v-if="saving === preset.key" class="h-3.5 w-3.5 animate-spin" />
            {{ formatRemindAt(preset.at, locale) }}
          </span>
        </button>
      </div>

      <div class="grid gap-1.5 pt-1">
        <label for="remind-custom" class="text-xs font-medium text-white/60 light:text-gray-600">{{ $t('chat.remindOther') }}</label>
        <input
          id="remind-custom"
          v-model="custom"
          type="datetime-local"
          data-test="remind-custom"
          :min="toLocalInput(new Date())"
          class="h-9 rounded-md border px-2 text-sm bg-white/[0.04] border-white/[0.1] text-white light:bg-white light:border-gray-200 light:text-gray-900"
        />
      </div>

      <DialogFooter class="gap-2">
        <Button variant="ghost" @click="openRemind(null)">{{ $t('common.cancel') }}</Button>
        <Button data-test="remind-save" :disabled="!customValid || !!saving" @click="customAt && remind('custom', customAt)">
          <Loader2 v-if="saving === 'custom'" class="mr-2 h-4 w-4 animate-spin" />
          {{ $t('chat.remindSet') }}
        </Button>
      </DialogFooter>
    </DialogContent>
  </Dialog>
</template>
