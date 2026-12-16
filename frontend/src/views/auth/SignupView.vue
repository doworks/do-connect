<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Eye, EyeOff, Loader2, Check } from 'lucide-vue-next'
import AuthShell from '@/components/setup/AuthShell.vue'
import { ui } from '@/components/setup/styles'
import { setLocale } from '@/i18n'
import {
  getSignupConfig,
  signup,
  formatDays,
  SIGNUP_MIN_PASSWORD,
  PENDING_EMAIL_KEY,
  type SignupConfig
} from '@/lib/signup'

const { t, locale } = useI18n()
const router = useRouter()

const config = ref<SignupConfig | null>(null)
const companyName = ref('')
const fullName = ref('')
const email = ref('')
const password = ref('')
const showPassword = ref(false)
const language = computed<'en' | 'ar'>(() => (locale.value === 'ar' ? 'ar' : 'en'))
const isSubmitting = ref(false)
const error = ref('')

const trialLine = computed(() => t('signup.trialLine', { days: formatDays(config.value?.trial_days ?? 14, locale.value) }))

onMounted(async () => {
  config.value = await getSignupConfig()
})

function chooseLanguage(code: 'en' | 'ar') {
  if (code !== locale.value) setLocale(code)
}

async function submit() {
  error.value = ''
  const addr = email.value.trim()
  if (!companyName.value.trim() || !fullName.value.trim() || !addr || !password.value) {
    error.value = t('signup.fillAll')
    return
  }
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(addr)) {
    error.value = t('signup.invalidEmail')
    return
  }
  if (password.value.length < SIGNUP_MIN_PASSWORD) {
    error.value = t('signup.passwordShort', { n: SIGNUP_MIN_PASSWORD })
    return
  }
  isSubmitting.value = true
  try {
    const res = await signup({
      company_name: companyName.value.trim(),
      full_name: fullName.value.trim(),
      email: addr,
      password: password.value,
      language: language.value
    })
    sessionStorage.setItem(PENDING_EMAIL_KEY, res.email || addr)
    sessionStorage.setItem(PENDING_EMAIL_KEY + '_sent', String(Date.now()))
    router.push({ name: 'verify', query: { email: res.email || addr } })
  } catch (e: any) {
    error.value = e?.response?.data?.message || t('signup.failed')
  } finally {
    isSubmitting.value = false
  }
}
</script>

<template>
  <AuthShell>
    <div v-if="config && !config.enabled" class="space-y-[16px] text-center" data-testid="signup-closed">
      <h1 class="text-[24px] leading-[32px] font-bold">{{ $t('signup.closedTitle') }}</h1>
      <p :class="ui.muted">{{ $t('signup.closedText') }}</p>
      <RouterLink to="/login" :class="ui.link">{{ $t('signup.signIn') }}</RouterLink>
    </div>

    <form v-else class="flex flex-col gap-[20px]" novalidate @submit.prevent="submit">
      <div>
        <h1 class="mb-[8px] text-[28px] font-bold leading-tight tracking-[-0.01em]">{{ $t('signup.title') }}</h1>
        <p :class="[ui.muted, 'text-[15px] leading-relaxed']">{{ $t('signup.subtitle') }}</p>
      </div>

      <div class="space-y-[6px]">
        <label for="su-company" :class="ui.label">{{ $t('signup.companyName') }}</label>
        <input id="su-company" v-model="companyName" :class="ui.input" type="text" autocomplete="organization" maxlength="255" :placeholder="$t('signup.companyPlaceholder')" :disabled="isSubmitting" />
      </div>
      <div class="space-y-[6px]">
        <label for="su-name" :class="ui.label">{{ $t('signup.yourName') }}</label>
        <input id="su-name" v-model="fullName" :class="ui.input" type="text" autocomplete="name" maxlength="255" :placeholder="$t('signup.yourNamePlaceholder')" :disabled="isSubmitting" />
      </div>
      <div class="space-y-[6px]">
        <label for="su-email" :class="ui.label">{{ $t('signup.workEmail') }}</label>
        <input id="su-email" v-model="email" :class="ui.input" type="email" dir="ltr" autocomplete="email" inputmode="email" :placeholder="$t('signup.emailPlaceholder')" :disabled="isSubmitting" />
      </div>
      <div class="space-y-[6px]">
        <label for="su-password" :class="ui.label">{{ $t('signup.password') }}</label>
        <div class="relative">
          <input
            id="su-password"
            v-model="password"
            :class="[ui.input, 'pe-[44px]']"
            :type="showPassword ? 'text' : 'password'"
            autocomplete="new-password"
            dir="ltr"
            :disabled="isSubmitting"
            aria-describedby="su-password-hint"
          />
          <button
            type="button"
            class="absolute inset-y-[0px] end-[0px] flex w-[44px] items-center justify-center text-white/50 hover:text-white light:text-[#6B7280] light:hover:text-[#111827]"
            :aria-label="showPassword ? $t('signup.hidePassword') : $t('signup.showPassword')"
            data-testid="toggle-password"
            @click="showPassword = !showPassword"
          >
            <EyeOff v-if="showPassword" class="h-[18px] w-[18px]" />
            <Eye v-else class="h-[18px] w-[18px]" />
          </button>
        </div>
        <p id="su-password-hint" :class="[ui.muted, 'text-[13px]']">{{ $t('signup.passwordHint', { n: SIGNUP_MIN_PASSWORD }) }}</p>
      </div>
      <div class="space-y-[6px]">
        <span :class="ui.label">{{ $t('signup.language') }}</span>
        <div class="grid grid-cols-2 gap-[8px]" role="radiogroup" :aria-label="$t('signup.language')">
          <button
            v-for="opt in ([{ code: 'en', label: 'English' }, { code: 'ar', label: 'العربية' }] as const)"
            :key="opt.code"
            type="button"
            role="radio"
            :aria-checked="language === opt.code"
            :lang="opt.code"
            :data-testid="`lang-${opt.code}`"
            :class="[
              'h-[44px] rounded-[10px] text-[15px] font-medium transition-colors',
              language === opt.code
                ? 'border-2 border-[#10b981] bg-emerald-500/10 text-white light:border-[#047857] light:bg-[#F0FDF8] light:text-[#111827]'
                : 'border border-white/[0.12] text-white/70 hover:bg-white/[0.04] light:border-[#D1D5DB] light:text-[#374151] light:hover:bg-gray-50'
            ]"
            @click="chooseLanguage(opt.code)"
          >{{ opt.label }}</button>
        </div>
      </div>

      <p v-if="error" :class="ui.error" role="alert" data-testid="signup-error">{{ error }}</p>

      <button type="submit" :class="[ui.primary, 'w-full']" :disabled="isSubmitting" data-testid="signup-submit">
        <Loader2 v-if="isSubmitting" class="h-[20px] w-[20px] animate-spin" />
        {{ $t('signup.submit') }}
      </button>

      <p class="flex items-center justify-center gap-[8px] text-[14px] leading-[20px] text-white/70 light:text-[#374151]" data-testid="trial-line">
        <Check class="h-[16px] w-[16px] text-emerald-400 light:text-[#047857]" />
        {{ trialLine }}
      </p>
      <p :class="[ui.muted, 'text-center text-[14px] leading-[20px]']">
        {{ $t('signup.haveAccount') }}
        <RouterLink to="/login" :class="[ui.link, '!text-[14px] leading-[20px]']">{{ $t('signup.signIn') }}</RouterLink>
      </p>
    </form>
  </AuthShell>
</template>
