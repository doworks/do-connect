<script setup lang="ts">
import { ref, computed, onMounted, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, Plus, X, Check, Copy, AlertCircle } from 'lucide-vue-next'
import { toast } from 'vue-sonner'
import StepHeading from './StepHeading.vue'
import StepFooter from './StepFooter.vue'
import { ui } from './styles'
import { api } from '@/services/api'
import { sendInvite } from '@/lib/onboardingInvites'

const MAX_INVITES = 10
const emit = defineEmits<{ back: []; next: [] }>()
const { t, locale } = useI18n()

interface Row {
  key: number
  email: string
  roleId: string
  status: 'idle' | 'sending' | 'sent' | 'failed' | 'invalid'
  link?: string
  emailed?: boolean
  error?: string
}

interface RoleOption {
  id: string
  name: string
}

const roles = ref<RoleOption[]>([])
let nextKey = 1
const rows = ref<Row[]>([])
const isSending = ref(false)
const formError = ref('')

const defaultRoleId = computed(() => roles.value.find(r => r.name === 'agent')?.id || roles.value[0]?.id || '')
const sentCount = computed(() => rows.value.filter(r => r.status === 'sent').length)
const canAdd = computed(() => rows.value.length < MAX_INVITES)

function roleLabel(name: string) {
  return ['admin', 'manager', 'agent'].includes(name) ? t(`setup.team.${name}`) : name
}

function newRow(): Row {
  return { key: nextKey++, email: '', roleId: defaultRoleId.value, status: 'idle' }
}

onMounted(async () => {
  try {
    const res = await api.get('/roles', { params: { limit: 100 } })
    const list: any[] = res.data?.data?.roles || res.data?.roles || []
    const order = ['agent', 'manager', 'admin']
    roles.value = list
      .filter(r => r.is_system && order.includes(r.name))
      .sort((a, b) => order.indexOf(a.name) - order.indexOf(b.name))
      .map(r => ({ id: r.id, name: r.name }))
  } catch {
    roles.value = []
  }
  rows.value = [newRow(), newRow(), newRow()]
})

function addRow() {
  if (!canAdd.value) return
  rows.value.push(newRow())
  const key = rows.value[rows.value.length - 1].key
  nextTick(() => document.getElementById(`invite-email-${key}`)?.focus())
}

function removeRow(key: number) {
  rows.value = rows.value.filter(r => r.key !== key)
  if (!rows.value.length) rows.value.push(newRow())
}

const emailRe = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

async function sendAll() {
  formError.value = ''
  const pending = rows.value.filter(r => r.email.trim() && r.status !== 'sent')
  if (!pending.length) {
    formError.value = sentCount.value ? '' : t('setup.team.noneToSend')
    if (sentCount.value) emit('next')
    return
  }
  let invalid = false
  for (const r of pending) {
    if (!emailRe.test(r.email.trim())) {
      r.status = 'invalid'
      invalid = true
    } else if (r.status === 'invalid') {
      r.status = 'idle'
    }
  }
  if (invalid) return

  isSending.value = true
  for (const r of pending) {
    r.status = 'sending'
    try {
      const res = await sendInvite(r.email.trim(), r.roleId || defaultRoleId.value, locale.value === 'ar' ? 'ar' : 'en')
      r.status = 'sent'
      r.link = res.link
      r.emailed = res.emailed
    } catch (e: any) {
      r.status = 'failed'
      r.error = e?.response?.data?.message || ''
    }
  }
  isSending.value = false
}

async function copyLink(link?: string) {
  if (!link) return
  try {
    await navigator.clipboard.writeText(link)
    toast.success(t('setup.team.copied'))
  } catch {
    // Clipboard blocked: leave the link visible to copy by hand.
  }
}
</script>

<template>
  <StepHeading :title="$t('setup.team.title')" :subtitle="$t('setup.team.subtitle')" />

  <form :class="[ui.card, 'flex flex-col gap-[18px] p-[20px] sm:p-[24px]']" novalidate @submit.prevent="sendAll">
    <div class="hidden grid-cols-[1fr_170px_36px] gap-[12px] sm:grid">
      <span :class="ui.label">{{ $t('setup.team.email') }}</span>
      <span :class="ui.label">{{ $t('setup.team.role') }}</span>
      <span />
    </div>

    <div v-for="(row, i) in rows" :key="row.key" class="space-y-[6px]" :data-testid="`invite-row-${i}`">
      <div class="grid grid-cols-[1fr_36px] gap-[8px] sm:grid-cols-[1fr_170px_36px] sm:gap-[12px]">
        <input
          :id="`invite-email-${row.key}`"
          v-model="row.email"
          type="email"
          dir="ltr"
          inputmode="email"
          autocomplete="off"
          :aria-label="$t('setup.team.email')"
          :placeholder="$t('setup.team.emailPlaceholder')"
          :disabled="row.status === 'sent' || row.status === 'sending'"
          :class="[ui.input, row.status === 'invalid' || row.status === 'failed' ? '!border-red-500/70 light:!border-red-400' : '']"
          @input="row.status === 'invalid' || row.status === 'failed' ? (row.status = 'idle') : null"
        />
        <select
          v-model="row.roleId"
          :aria-label="$t('setup.team.role')"
          :disabled="row.status === 'sent' || row.status === 'sending' || !roles.length"
          :class="[ui.select, 'order-3 col-span-2 sm:order-none sm:col-span-1']"
        >
          <option v-for="r in roles" :key="r.id" :value="r.id">{{ roleLabel(r.name) }}</option>
        </select>
        <button
          v-if="row.status !== 'sent'"
          type="button"
          class="flex h-[44px] w-[36px] items-center justify-center rounded-[8px] text-white/50 hover:bg-white/[0.06] hover:text-white light:text-[#6B7280] light:hover:bg-gray-100 light:hover:text-[#111827]"
          :aria-label="$t('setup.team.remove')"
          :data-testid="`invite-remove-${i}`"
          @click="removeRow(row.key)"
        >
          <X class="h-[16px] w-[16px]" />
        </button>
        <span v-else class="flex h-[44px] w-[36px] items-center justify-center text-emerald-400 light:text-[#047857]" :aria-label="$t('setup.team.sent')">
          <Check class="h-[20px] w-[20px]" />
        </span>
      </div>
      <p v-if="row.status === 'invalid'" :class="[ui.error, 'text-[13px]']">{{ $t('setup.team.invalidEmail') }}</p>
      <p v-else-if="row.status === 'failed'" :class="[ui.error, 'flex items-center gap-[6px] text-[13px]']">
        <AlertCircle class="h-[14px] w-[14px]" />{{ $t('setup.team.failed') }}<template v-if="row.error">: {{ row.error }}</template>
      </p>
      <div v-else-if="row.status === 'sent' && row.link" class="flex items-center gap-[8px] text-[13px] text-white/60 light:text-[#4B5563]">
        <span class="font-medium text-emerald-400 light:text-[#047857]">{{ row.emailed ? $t('setup.team.emailed') : $t('setup.team.sent') }}</span>
        <span class="min-w-[0px] flex-1 truncate" dir="ltr">{{ row.link }}</span>
        <button type="button" :class="[ui.link, '!text-[13px] inline-flex items-center gap-[4px]']" @click="copyLink(row.link)">
          <Copy class="h-[14px] w-[14px]" />{{ $t('setup.team.copyLink') }}
        </button>
      </div>
    </div>

    <button v-if="canAdd" type="button" :class="[ui.link, 'inline-flex items-center gap-[6px] self-start !text-[14px] leading-[20px]']" data-testid="invite-add" @click="addRow">
      <Plus class="h-[16px] w-[16px]" />{{ $t('setup.team.addAnother') }}
    </button>
    <p v-else :class="[ui.muted, 'text-[13px]']">{{ $t('setup.team.maxReached') }}</p>

    <p v-if="formError" :class="ui.error" role="alert" data-testid="invite-error">{{ formError }}</p>
    <p v-if="sentCount" class="text-[14px] leading-[20px] text-emerald-400 light:text-[#047857]" data-testid="invite-summary">{{ $t('setup.team.sentSummary', { n: sentCount }) }}</p>

    <button v-if="!sentCount || rows.some(r => r.email.trim() && r.status !== 'sent')" type="submit" :class="ui.primary" :disabled="isSending" data-testid="invite-send">
      <Loader2 v-if="isSending" class="h-[20px] w-[20px] animate-spin" />
      {{ $t('setup.team.send') }}
    </button>
    <button v-else type="button" :class="ui.primary" data-testid="invite-continue" @click="emit('next')">{{ $t('setup.continue') }}</button>
  </form>

  <StepFooter back :later="!sentCount" @back="emit('back')" @later="emit('next')" />
</template>
