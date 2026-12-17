<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { Loader2 } from 'lucide-vue-next'
import { toast } from 'vue-sonner'
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover'
import BrandMark from '@/components/setup/BrandMark.vue'
import LanguageToggle from '@/components/setup/LanguageToggle.vue'
import SetupCompanyStep from '@/components/setup/SetupCompanyStep.vue'
import SetupWhatsAppStep from '@/components/setup/SetupWhatsAppStep.vue'
import SetupTeamStep from '@/components/setup/SetupTeamStep.vue'
import SetupMessageStep from '@/components/setup/SetupMessageStep.vue'
import { ui } from '@/components/setup/styles'
import { useAuthStore } from '@/stores/auth'
import { getOnboarding, saveOnboarding, formatDays, dirFor, SETUP_STEPS, type OnboardingState } from '@/lib/signup'
import { countryName } from '@/lib/countries'

const { t, locale } = useI18n()
const router = useRouter()
const authStore = useAuthStore()

const state = ref<OnboardingState | null>(null)
const current = ref(1)
const furthest = ref(1)
const dir = computed(() => dirFor(locale.value))

const steps = computed(() => [
  { n: 1, title: t('setup.steps.company'), hint: t('setup.steps.companyHint') },
  { n: 2, title: t('setup.steps.whatsapp'), hint: t('setup.steps.whatsappHint') },
  { n: 3, title: t('setup.steps.team'), hint: t('setup.steps.teamHint') },
  { n: 4, title: t('setup.steps.message'), hint: t('setup.steps.messageHint') }
])

function stepState(n: number): 'done' | 'current' | 'next' {
  if (n === current.value) return 'current'
  return n < furthest.value ? 'done' : 'next'
}

function stepHint(n: number, fallback: string): string {
  const s = state.value
  if (n === 1 && stepState(1) === 'done' && s?.company_name) {
    return s.country ? `${s.company_name} · ${countryName(s.country, locale.value)}` : s.company_name
  }
  return fallback
}

const trialTitle = computed(() => {
  const s = state.value
  if (!s) return ''
  if (!s.trial_ends_at) return t('setup.trialFull', { days: formatDays(s.trial_days, locale.value) })
  if (s.trial_days_left <= 0) return t('setup.trialEndsToday')
  if (s.trial_days_left >= s.trial_days) return t('setup.trialFull', { days: formatDays(s.trial_days, locale.value) })
  return t('setup.trialLeft', { days: formatDays(s.trial_days_left, locale.value) })
})

const helpText = computed(() => [t('setup.helpCompany'), t('setup.helpWhatsapp'), t('setup.helpTeam'), t('setup.helpMessage')][current.value - 1])

onMounted(async () => {
  if (!authStore.hasPermission('organizations', 'write')) {
    router.replace('/')
    return
  }
  try {
    const s = await getOnboarding()
    if (!s.applies || s.completed) {
      router.replace('/chat')
      return
    }
    state.value = s
    current.value = Math.min(Math.max(s.step || 1, 1), SETUP_STEPS)
    furthest.value = current.value
  } catch {
    router.replace('/')
  }
})

async function goTo(n: number) {
  if (n < 1 || n > SETUP_STEPS) return
  current.value = n
  if (n > furthest.value) {
    furthest.value = n
    try {
      state.value = await saveOnboarding({ step: n })
    } catch {
      toast.error(t('setup.saveFailed'))
    }
  }
  document.getElementById('setup-main')?.scrollTo?.({ top: 0 })
}

function canJump(n: number) {
  return n !== current.value && n <= furthest.value
}

async function finish(to = '/chat') {
  try {
    state.value = await saveOnboarding({ completed: true, step: SETUP_STEPS })
  } catch {
    toast.error(t('setup.saveFailed'))
    return
  }
  router.push(to)
}

function onStateChange(s: OnboardingState) {
  state.value = s
}
</script>

<template>
  <div :dir="dir" :lang="locale" :class="[ui.page, 'lg:flex lg:h-screen']" data-testid="setup-page">
    <!-- Side stepper (wide screens), top bar and progress (narrow screens) -->
    <aside
      class="hidden lg:flex w-[320px] shrink-0 flex-col gap-[36px] border-e border-white/[0.08] bg-[#111113] px-[28px] py-[32px] light:border-[#E5E7EB] light:bg-white overflow-y-auto"
    >
      <BrandMark />
      <nav class="flex flex-col gap-[6px] leading-[1.2]" :aria-label="$t('setup.stepOf', { n: current, total: 4 })">
        <p class="mb-[10px] text-[13px] font-semibold uppercase tracking-[0.04em] text-white/60 light:text-[#4B5563]" data-testid="step-of">
          {{ $t('setup.stepOf', { n: current, total: 4 }) }}
        </p>
        <component
          :is="canJump(s.n) ? 'button' : 'div'"
          v-for="s in steps"
          :key="s.n"
          :type="canJump(s.n) ? 'button' : undefined"
          :data-testid="`stepper-${s.n}`"
          :data-state="stepState(s.n)"
          :aria-current="stepState(s.n) === 'current' ? 'step' : undefined"
          :class="[
            'flex items-start gap-[14px] rounded-[12px] p-[12px] text-start',
            stepState(s.n) === 'current'
              ? 'border border-emerald-500/30 bg-emerald-500/10 light:border-[#A7F3D0] light:bg-[#ECFDF5]'
              : '',
            canJump(s.n) ? 'hover:bg-white/[0.04] light:hover:bg-gray-50 cursor-pointer' : ''
          ]"
          @click="canJump(s.n) && goTo(s.n)"
        >
          <span
            v-if="stepState(s.n) === 'done'"
            class="flex h-[28px] w-[28px] flex-none items-center justify-center rounded-full bg-emerald-500/20 light:bg-[#D1FAE5]"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" class="text-emerald-400 light:text-[#047857]" aria-hidden="true"><path d="M20 6 9 17l-5-5" /></svg>
          </span>
          <span
            v-else-if="stepState(s.n) === 'current'"
            class="flex h-[28px] w-[28px] flex-none items-center justify-center rounded-full bg-[#047857] text-[14px] leading-[20px] font-bold text-white"
          >{{ s.n }}</span>
          <span
            v-else
            class="box-border flex h-[28px] w-[28px] flex-none items-center justify-center rounded-full border-2 border-white/20 text-[13px] font-semibold text-white/60 light:border-[#D1D5DB] light:text-[#4B5563]"
          >{{ s.n }}</span>
          <span class="min-w-[0px]">
            <span class="block text-[15px] font-semibold">{{ s.title }}</span>
            <span class="mt-[1px] block text-[13px] text-white/60 light:text-[#4B5563]">{{ stepHint(s.n, s.hint) }}</span>
          </span>
        </component>
      </nav>
      <div v-if="state" class="mt-auto rounded-[12px] bg-amber-500/10 p-[16px] text-[14px] leading-normal text-amber-200 light:bg-[#FEF3C7] light:text-[#78350F]" data-testid="trial-box">
        <strong class="mb-[2px] block">{{ trialTitle }}</strong>
        {{ $t('setup.trialText') }}
      </div>
    </aside>

    <main id="setup-main" class="flex min-w-[0px] flex-1 flex-col gap-[28px] px-[20px] pb-[40px] pt-[20px] sm:px-[40px] lg:overflow-y-auto lg:px-[56px] lg:pt-[28px]">
      <div class="flex items-center justify-between gap-[12px] lg:justify-end">
        <div class="lg:hidden"><BrandMark /></div>
        <div class="flex items-center gap-[12px]">
          <RouterLink to="/chat" :class="[ui.textButton, 'hidden sm:inline']" data-testid="go-inbox">{{ $t('setup.goToInbox') }}</RouterLink>
          <LanguageToggle />
          <Popover>
            <PopoverTrigger as-child>
              <button type="button" :class="ui.textButton" data-testid="help">{{ $t('setup.help') }}</button>
            </PopoverTrigger>
            <PopoverContent :dir="dir" align="end" class="w-[320px] space-y-[8px] bg-[#141416] text-white border-white/[0.1] light:bg-white light:text-[#111827] light:border-[#E5E7EB]" data-testid="help-panel">
              <p class="font-semibold">{{ $t('setup.helpTitle') }}</p>
              <p class="text-[14px] leading-relaxed text-white/70 light:text-[#4B5563]">{{ helpText }}</p>
              <p class="text-[14px] leading-relaxed text-white/70 light:text-[#4B5563]">{{ $t('setup.helpLater') }}</p>
            </PopoverContent>
          </Popover>
        </div>
      </div>

      <!-- Narrow screens: compact progress -->
      <div class="lg:hidden" data-testid="mobile-progress">
        <p class="mb-[8px] text-[13px] font-semibold uppercase tracking-[0.04em] text-white/60 light:text-[#4B5563]">
          {{ $t('setup.stepOf', { n: current, total: 4 }) }}
        </p>
        <div class="flex gap-[6px]">
          <button
            v-for="s in steps"
            :key="s.n"
            type="button"
            :disabled="!canJump(s.n)"
            :aria-label="s.title"
            :class="[
              'h-[6px] flex-1 rounded-full',
              stepState(s.n) === 'next' ? 'bg-white/10 light:bg-[#E5E7EB]' : 'bg-[#047857]',
              stepState(s.n) === 'done' ? 'opacity-60' : ''
            ]"
            @click="goTo(s.n)"
          />
        </div>
      </div>

      <div v-if="!state" class="flex flex-1 items-center justify-center py-[96px]">
        <Loader2 class="h-[24px] w-[24px] animate-spin text-white/50 light:text-[#6B7280]" />
      </div>

      <div v-else class="flex w-full max-w-[640px] flex-col gap-[24px]">
        <SetupCompanyStep v-if="current === 1" :state="state" @saved="(s) => { onStateChange(s); goTo(2) }" />
        <SetupWhatsAppStep
          v-else-if="current === 2"
          :state="state"
          @back="goTo(1)"
          @next="goTo(3)"
          @connected="(s) => onStateChange(s)"
        />
        <SetupTeamStep v-else-if="current === 3" @back="goTo(2)" @next="goTo(4)" />
        <SetupMessageStep v-else :state="state" @back="goTo(3)" @connect="goTo(2)" @finish="finish('/chat')" />
      </div>

      <div v-if="state" class="rounded-[12px] bg-amber-500/10 p-[16px] text-[14px] leading-normal text-amber-200 light:bg-[#FEF3C7] light:text-[#78350F] lg:hidden">
        <strong class="mb-[2px] block">{{ trialTitle }}</strong>
        {{ $t('setup.trialText') }}
      </div>
      <RouterLink to="/chat" :class="[ui.quietLink, 'sm:hidden text-center !text-[14px] leading-[20px]']">{{ $t('setup.goToInbox') }}</RouterLink>
    </main>
  </div>
</template>
