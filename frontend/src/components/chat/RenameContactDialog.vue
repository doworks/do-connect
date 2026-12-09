<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, Pencil, Undo2 } from 'lucide-vue-next'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { contactTitle } from '@/lib/chatDisplay'
import { formatPhone } from '@/lib/phone'
import { useChatSettings } from '@/composables/useChatSettings'
import { useContactActions } from '@/composables/useContactActions'

// The rename box, opened from a chat list row's menu, the chat header's menu
// or the pencil beside the chat's name. A name typed here stays, even when the
// clinic renames the patient; "Switch back" returns to the clinic's name.
const { t } = useI18n()
const { defaultCountryCode } = useChatSettings()
const { renameTarget, closeRename, renameContact, resetContactName } = useContactActions()

const name = ref('')
const saving = ref(false)
const input = ref<InstanceType<typeof Input> | null>(null)

const contact = computed(() => renameTarget.value)
const metadata = computed(() => contact.value?.metadata || {})
const renamedByStaff = computed(() => 'staff_name' in metadata.value)
const earlierName = computed(() => String(metadata.value.clinic_name || '').replace(/^(AR|EN) · /, ''))
const fromPatientRecord = computed(() => !renamedByStaff.value && (metadata.value.frappe_patients?.length || 0) > 0)
const current = computed(() => (contact.value ? contactTitle(contact.value) : ''))
const changed = computed(() => name.value.trim() !== '' && name.value.trim() !== current.value)

watch(contact, async (value) => {
  if (!value) return
  // The number is shown below; start empty rather than with it.
  name.value = value.name ? contactTitle(value) : ''
  saving.value = false
  await nextTick()
  const el = (input.value as any)?.$el as HTMLInputElement | undefined
  el?.focus()
  el?.select()
})

async function save() {
  if (!contact.value || saving.value) return
  if (!changed.value) {
    closeRename()
    return
  }
  saving.value = true
  if (await renameContact(contact.value, name.value.trim())) closeRename()
  saving.value = false
}

async function switchBack() {
  if (!contact.value || saving.value) return
  saving.value = true
  if (await resetContactName(contact.value)) closeRename()
  saving.value = false
}
</script>

<template>
  <Dialog :open="!!contact" @update:open="(open) => { if (!open) closeRename() }">
    <DialogContent class="max-w-sm" data-test="rename-dialog">
      <DialogHeader>
        <DialogTitle class="text-sm flex items-center gap-2"><Pencil class="h-4 w-4" />{{ t('chat.renameChatTitle') }}</DialogTitle>
        <p v-if="contact" class="text-xs text-muted-foreground" dir="ltr">{{ formatPhone(contact.phone_number, defaultCountryCode) }}</p>
      </DialogHeader>
      <form class="space-y-3" @submit.prevent="save">
        <Input
          ref="input"
          v-model="name"
          maxlength="100"
          dir="auto"
          data-test="rename-input"
        />
        <p v-if="fromPatientRecord" class="text-xs text-muted-foreground">{{ t('chat.renamePatientHint') }}</p>
        <div v-if="renamedByStaff" class="flex items-center justify-between gap-2 rounded-md bg-muted/50 px-2.5 py-1.5 text-xs">
          <span class="min-w-0 truncate text-muted-foreground" dir="auto">
            {{ earlierName ? t('chat.earlierName', { name: earlierName }) : t('chat.earlierNameNumber') }}
          </span>
          <button
            type="button"
            class="shrink-0 inline-flex items-center gap-1 font-medium text-emerald-500 hover:text-emerald-400 light:text-emerald-700 light:hover:text-emerald-800 disabled:opacity-50"
            data-test="rename-switch-back"
            :disabled="saving"
            @click="switchBack"
          >
            <Undo2 class="h-3.5 w-3.5" />{{ t('chat.useEarlierName') }}
          </button>
        </div>
        <DialogFooter>
          <Button type="button" variant="ghost" size="sm" @click="closeRename">{{ t('common.cancel') }}</Button>
          <Button type="submit" size="sm" class="bg-emerald-600 hover:bg-emerald-500 text-white" data-test="rename-save" :disabled="!changed || saving">
            <Loader2 v-if="saving" class="h-4 w-4 animate-spin mr-1" />
            {{ t('chat.renameSave') }}
          </Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
