<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, nextTick } from 'vue'
import { useRouter, useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { PinInputRoot, PinInputInput } from 'reka-ui'
import { Loader2, MailCheck } from 'lucide-vue-next'
import { toast } from 'vue-sonner'
import AuthShell from '@/components/setup/AuthShell.vue'
import { ui } from '@/components/setup/styles'
import { useAuthStore } from '@/stores/auth'
import { verifySignup, resendSignupCode, apiErrorType, PENDING_EMAIL_KEY } from '@/lib/signup'

const RESEND_SECS = 60

const { t, locale } = useI18n()
const router = useRouter()
const route = useRoute()
const authStore = useAuthStore()

const email = ref('')
const digits = ref<number[]>([])
const code = computed(() => digits.value.join(''))
const isVerifying = ref(false)
const isResending = ref(false)
const error = ref('')
const locked = ref(false)
const secondsLeft = ref(0)
let timer: number | undefined

function startCountdown(fromMs: number, secs = RESEND_SECS) {
  const end = fromMs + secs * 1000
  const tick = () => {
    secondsLeft.value = Math.max(0, Math.ceil((end - Date.now()) / 1000))
    if (secondsLeft.value === 0 && timer) {
      clearInterval(timer)
      timer = undefined
    }
  }
  if (timer) clearInterval(timer)
  tick()
  if (secondsLeft.value > 0) timer = window.setInterval(tick, 250)
}

onMounted(() => {
  email.value = (route.query.email as string) || sessionStorage.getItem(PENDING_EMAIL_KEY) || ''
  const sent = Number(sessionStorage.getItem(PENDING_EMAIL_KEY + '_sent') || 0)
  if (sent) startCountdown(sent)
  nextTick(() => document.getElementById('code-0')?.focus())
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})

async function submit() {
  if (code.value.length !== 6 || isVerifying.value || locked.value) return
  error.value = ''
  isVerifying.value = true
  try {
    const data = await verifySignup(email.value, code.value)
    authStore.setAuth({ user: data.user })
    sessionStorage.removeItem(PENDING_EMAIL_KEY)
    sessionStorage.removeItem(PENDING_EMAIL_KEY + '_sent')
    toast.success(t('verify.verified'))
    router.push('/setup')
  } catch (e: any) {
    const type = apiErrorType(e)
    const left = e?.response?.data?.data?.attempts_left
    if (type === 'CodeExpired') {
      error.value = t('verify.expired')
      locked.value = true
    } else if (type === 'TooManyAttempts') {
      error.value = t('verify.tooMany')
      locked.value = true
    } else if (type === 'WrongCode') {
      error.value = typeof left === 'number' ? t('verify.wrongCodeLeft', { n: left }) : t('verify.wrongCode')
    } else {
      error.value = e?.response?.data?.message || t('verify.failed')
    }
    digits.value = []
    nextTick(() => document.getElementById('code-0')?.focus())
  } finally {
    isVerifying.value = false
  }
}

async function resend() {
  if (secondsLeft.value > 0 || isResending.value || !email.value) return
  isResending.value = true
  try {
    await resendSignupCode(email.value, locale.value === 'ar' ? 'ar' : 'en')
    sessionStorage.setItem(PENDING_EMAIL_KEY + '_sent', String(Date.now()))
    startCountdown(Date.now())
    error.value = ''
    locked.value = false
    digits.value = []
    toast.success(t('verify.resent'))
    nextTick(() => document.getElementById('code-0')?.focus())
  } catch (e: any) {
    const wait = e?.response?.data?.data?.retry_after_secs
    if (typeof wait === 'number') {
      startCountdown(Date.now(), wait)
    } else {
      error.value = e?.response?.data?.message || t('verify.failed')
    }
  } finally {
    isResending.value = false
  }
}
</script>

<template>
  <AuthShell>
    <div v-if="!email" class="space-y-[16px] text-center">
      <p :class="ui.muted">{{ $t('verify.noEmail') }}</p>
      <RouterLink to="/signup" :class="ui.link">{{ $t('signup.startTrial') }}</RouterLink>
    </div>

    <form v-else class="flex flex-col gap-[24px]" novalidate @submit.prevent="submit">
      <div>
        <div class="mb-[16px] flex h-[48px] w-[48px] items-center justify-center rounded-full bg-emerald-500/15 light:bg-[#D1FAE5]">
          <MailCheck class="h-[24px] w-[24px] text-emerald-400 light:text-[#047857]" />
        </div>
        <h1 class="mb-[8px] text-[28px] font-bold leading-tight tracking-[-0.01em]">{{ $t('verify.title') }}</h1>
        <i18n-t keypath="verify.subtitle" tag="p" :class="[ui.muted, 'text-[15px] leading-relaxed']">
          <template #email><bdi class="font-semibold text-white light:text-[#111827]" data-testid="verify-email">{{ email }}</bdi></template>
        </i18n-t>
      </div>

      <div class="space-y-[8px]">
        <label for="code-0" :class="ui.label">{{ $t('verify.codeLabel') }}</label>
        <PinInputRoot
          v-model="digits"
          dir="ltr"
          otp
          type="number"
          placeholder=""
          :disabled="isVerifying"
          class="flex justify-between gap-[8px] sm:gap-[12px]"
          data-testid="code-input"
          @complete="submit"
        >
          <PinInputInput
            v-for="(_, i) in 6"
            :id="`code-${i}`"
            :key="i"
            :index="i"
            :aria-label="`${$t('verify.codeLabel')} ${i + 1}`"
            :class="[
              'h-[56px] w-full min-w-[0px] rounded-[10px] border text-center text-[24px] leading-[32px] font-semibold tabular-nums',
              'border-white/[0.15] bg-white/[0.04] text-white focus:outline-none focus:border-[#10b981] focus:ring-2 focus:ring-[#10b981]/30',
              'light:border-[#D1D5DB] light:bg-white light:text-[#111827] light:focus:border-[#047857] light:focus:ring-[#047857]/20',
              error ? '!border-red-500/70 light:!border-red-400' : ''
            ]"
          />
        </PinInputRoot>
        <p v-if="error" :class="ui.error" role="alert" data-testid="verify-error">{{ error }}</p>
      </div>

      <button type="submit" :class="[ui.primary, 'w-full']" :disabled="isVerifying || code.length !== 6 || locked" data-testid="verify-submit">
        <Loader2 v-if="isVerifying" class="h-[20px] w-[20px] animate-spin" />
        {{ $t('verify.submit') }}
      </button>

      <div class="flex flex-col items-center gap-[12px] text-[14px] leading-[20px]">
        <button
          v-if="secondsLeft === 0"
          type="button"
          :class="[ui.link, '!text-[14px] leading-[20px] inline-flex items-center gap-[8px]']"
          :disabled="isResending"
          data-testid="resend"
          @click="resend"
        >
          <Loader2 v-if="isResending" class="h-[16px] w-[16px] animate-spin" />
          {{ $t('verify.resend') }}
        </button>
        <p v-else :class="ui.muted" data-testid="resend-countdown" aria-live="polite">{{ $t('verify.resendIn', { s: secondsLeft }) }}</p>
        <p :class="[ui.muted, 'text-[13px]']">{{ $t('verify.spamHint') }}</p>
        <RouterLink to="/signup" :class="[ui.quietLink, '!text-[14px] leading-[20px]']">{{ $t('verify.wrongEmail') }}</RouterLink>
      </div>
    </form>
  </AuthShell>
</template>
