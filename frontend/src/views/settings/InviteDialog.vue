<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { useRolesStore } from '@/stores/roles'
import { invitationsService, type Invitation } from '@/services/api'
import { toast } from 'vue-sonner'
import { Copy, Link, Loader2, Ban } from 'lucide-vue-next'
import { getErrorMessage } from '@/lib/api-utils'
import { formatDate } from '@/lib/utils'

const open = defineModel<boolean>('open', { default: false })

const { t } = useI18n()
const rolesStore = useRolesStore()

const roleId = ref('')
const email = ref('')
const isCreating = ref(false)
// The link of the invitation just made; the server shows the token only once.
const createdLink = ref('')

const invitations = ref<Invitation[]>([])
const isLoadingList = ref(false)
const revokingId = ref('')

const defaultRoleId = computed(() =>
  rolesStore.roles.find(r => r.is_default)?.id ||
  rolesStore.roles.find(r => r.name === 'agent' && r.is_system)?.id || '')

watch(open, (isOpen) => {
  if (!isOpen) return
  roleId.value = defaultRoleId.value
  email.value = ''
  createdLink.value = ''
  loadInvitations()
})

async function loadInvitations() {
  isLoadingList.value = true
  try {
    const response = await invitationsService.list()
    const data = (response.data as any).data || response.data
    invitations.value = data.invitations || []
  } catch (e) {
    toast.error(getErrorMessage(e, t('common.failedLoad', { resource: t('users.invitationsTitle') })))
  } finally {
    isLoadingList.value = false
  }
}

function inviteLink(token: string) {
  const basePath = ((window as any).__BASE_PATH__ ?? '').replace(/\/$/, '')
  return `${window.location.origin}${basePath}/register?invite=${encodeURIComponent(token)}`
}

async function createInvitation() {
  if (!roleId.value) { toast.error(t('users.selectRoleRequired')); return }
  const trimmed = email.value.trim()
  if (trimmed && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmed)) { toast.error(t('validation.email')); return }
  isCreating.value = true
  try {
    const response = await invitationsService.create({ role_id: roleId.value, email: trimmed || undefined })
    const created: Invitation = (response.data as any).data || response.data
    createdLink.value = created.token ? inviteLink(created.token) : ''
    toast.success(t('users.inviteCreated'))
    await loadInvitations()
  } catch (e) {
    toast.error(getErrorMessage(e, t('users.inviteFailed')))
  } finally {
    isCreating.value = false
  }
}

async function copyLink() {
  try {
    await navigator.clipboard.writeText(createdLink.value)
    toast.success(t('users.inviteLinkCopied'))
  } catch {
    toast.error(t('common.clipboardFailed'))
  }
}

async function revoke(inv: Invitation) {
  revokingId.value = inv.id
  try {
    await invitationsService.revoke(inv.id)
    toast.success(t('users.inviteRevoked'))
    await loadInvitations()
  } catch (e) {
    toast.error(getErrorMessage(e, t('users.inviteRevokeFailed')))
  } finally {
    revokingId.value = ''
  }
}

const statusClass: Record<string, string> = {
  pending: 'border-green-600 text-green-600',
  used: 'border-blue-600 text-blue-600',
  revoked: 'border-red-500 text-red-500',
  expired: 'text-muted-foreground',
}
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent class="max-w-lg grid-cols-[minmax(0,1fr)]" data-test="invite-dialog">
      <DialogHeader>
        <DialogTitle>{{ $t('users.inviteTitle') }}</DialogTitle>
        <DialogDescription>{{ $t('users.inviteDesc') }}</DialogDescription>
      </DialogHeader>

      <div class="space-y-4 pt-2">
        <div class="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div class="space-y-2">
            <Label for="invite-role">{{ $t('users.role') }} <span class="text-destructive">*</span></Label>
            <Select v-model="roleId">
              <SelectTrigger id="invite-role" data-test="invite-role">
                <SelectValue :placeholder="$t('users.selectRole')" />
              </SelectTrigger>
              <SelectContent>
                <SelectItem v-for="role in rolesStore.roles" :key="role.id" :value="role.id">
                  <span class="capitalize">{{ role.name }}</span>
                </SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div class="space-y-2">
            <Label for="invite-email">{{ $t('users.inviteEmail') }}</Label>
            <Input id="invite-email" v-model="email" type="email" :placeholder="$t('users.emailPlaceholder')" data-test="invite-email" />
          </div>
        </div>
        <p class="text-xs text-muted-foreground">{{ $t('users.inviteEmailHint') }}</p>
        <div class="flex justify-end">
          <Button :disabled="isCreating || !roleId" data-test="invite-create" @click="createInvitation">
            <Loader2 v-if="isCreating" class="h-4 w-4 mr-2 animate-spin" />
            <Link v-else class="h-4 w-4 mr-2" />
            {{ $t('users.inviteCreate') }}
          </Button>
        </div>

        <div v-if="createdLink" class="rounded-lg border border-green-600/40 bg-green-500/5 p-3 space-y-2" data-test="invite-link-box">
          <Label for="invite-link">{{ $t('users.inviteLinkLabel') }}</Label>
          <div class="flex gap-2">
            <Input id="invite-link" :model-value="createdLink" readonly class="font-mono text-xs" data-test="invite-link" @focus="($event.target as HTMLInputElement).select()" />
            <Button variant="outline" size="sm" class="shrink-0" data-test="invite-copy" @click="copyLink">
              <Copy class="h-4 w-4 mr-1" />{{ $t('users.inviteCopy') }}
            </Button>
          </div>
          <p class="text-xs text-amber-500 light:text-amber-700">{{ $t('users.inviteCopyOnce') }}</p>
        </div>

        <div class="border-t pt-3">
          <p class="text-sm font-medium mb-2">{{ $t('users.invitationsTitle') }}</p>
          <div v-if="isLoadingList && invitations.length === 0" class="flex justify-center py-4">
            <Loader2 class="h-5 w-5 animate-spin text-muted-foreground" />
          </div>
          <p v-else-if="invitations.length === 0" class="text-sm text-muted-foreground py-2">{{ $t('users.invitationsEmpty') }}</p>
          <ul v-else class="max-h-60 overflow-y-auto divide-y rounded-md border" data-test="invite-list">
            <li v-for="inv in invitations" :key="inv.id" class="flex items-center gap-3 px-3 py-2 text-sm" :data-test="`invite-row-${inv.status}`">
              <div class="min-w-0 flex-1">
                <p class="truncate">{{ inv.email || $t('users.inviteAnyone') }}</p>
                <p class="truncate text-xs text-muted-foreground">
                  <span class="capitalize">{{ inv.role_name }}</span>
                  · {{ inv.status === 'pending' ? $t('users.inviteExpires', { date: formatDate(inv.expires_at) }) : formatDate(inv.created_at) }}
                </p>
              </div>
              <Badge variant="outline" class="shrink-0" :class="statusClass[inv.status]">{{ $t(`users.inviteStatus_${inv.status}`) }}</Badge>
              <Button
                v-if="inv.status === 'pending'"
                variant="ghost"
                size="sm"
                class="h-8 shrink-0 px-2 text-destructive"
                :disabled="revokingId === inv.id"
                :aria-label="$t('users.inviteRevoke')"
                data-test="invite-revoke"
                @click="revoke(inv)"
              >
                <Loader2 v-if="revokingId === inv.id" class="h-4 w-4 animate-spin" />
                <Ban v-else class="h-4 w-4 sm:mr-1" /><span class="hidden sm:inline">{{ $t('users.inviteRevoke') }}</span>
              </Button>
            </li>
          </ul>
        </div>
      </div>
    </DialogContent>
  </Dialog>
</template>
