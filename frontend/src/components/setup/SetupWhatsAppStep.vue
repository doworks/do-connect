<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { Loader2, CheckCircle2, Info } from 'lucide-vue-next'
import StepHeading from './StepHeading.vue'
import StepFooter from './StepFooter.vue'
import { ui } from './styles'
import { useEmbeddedSignup } from '@/composables/useEmbeddedSignup'
import { getOnboarding, type OnboardingState } from '@/lib/signup'

const props = defineProps<{ state: OnboardingState }>()
const emit = defineEmits<{ back: []; next: []; connected: [state: OnboardingState] }>()

const coexistence = ref(true)
const justConnected = ref(false)

const { isConfigLoaded, isAvailable, isConnectingFB, fetchWhatsAppConfig, launchWhatsAppSignup } = useEmbeddedSignup({
  onConnected: async () => {
    justConnected.value = true
    try {
      emit('connected', await getOnboarding())
    } catch {
      // The account is saved; the wizard state refreshes on the next step.
    }
  }
})

onMounted(fetchWhatsAppConfig)
</script>

<template>
  <StepHeading :title="$t('setup.whatsapp.title')" :subtitle="$t('setup.whatsapp.subtitle')" />

  <!-- Connected -->
  <div v-if="justConnected || props.state.whatsapp_connected" :class="[ui.card, 'flex flex-col gap-[18px] p-[20px] sm:p-[24px]']" data-testid="wa-connected">
    <div class="flex items-start gap-[14px]">
      <CheckCircle2 class="mt-[2px] h-[24px] w-[24px] flex-none text-emerald-400 light:text-[#047857]" />
      <div>
        <p class="m-[0px] text-[15px] font-semibold">{{ $t('setup.whatsapp.connected') }}</p>
        <p class="m-[0px] mt-[4px] text-[14px] leading-normal text-white/60 light:text-[#4B5563]">{{ $t('setup.whatsapp.connectedText') }}</p>
      </div>
    </div>
    <button type="button" :class="ui.primary" data-testid="wa-continue" @click="emit('next')">{{ $t('setup.continue') }}</button>
  </div>

  <!-- Loading the server's Meta app -->
  <div v-else-if="!isConfigLoaded" :class="[ui.card, 'flex items-center justify-center gap-[8px] p-[40px] text-[14px] leading-[20px] text-white/60 light:text-[#4B5563]']">
    <Loader2 class="h-[20px] w-[20px] animate-spin" />
    {{ $t('setup.whatsapp.loading') }}
  </div>

  <!-- This server has no Meta app yet -->
  <div v-else-if="!isAvailable" :class="[ui.card, 'flex items-start gap-[14px] p-[20px] sm:p-[24px]']" data-testid="wa-unavailable">
    <Info class="mt-[2px] h-[24px] w-[24px] flex-none text-sky-400 light:text-[#0861F2]" />
    <div>
      <p class="m-[0px] text-[15px] font-semibold">{{ $t('setup.whatsapp.unavailableTitle') }}</p>
      <p class="m-[0px] mt-[4px] text-[14px] leading-normal text-white/60 light:text-[#4B5563]">{{ $t('setup.whatsapp.unavailableText') }}</p>
    </div>
  </div>

  <!-- The design: which number, then Facebook -->
  <div v-else :class="[ui.card, 'flex flex-col gap-[18px] p-[20px] sm:p-[24px]']" data-testid="wa-choose">
    <p class="m-[0px] text-[15px] font-semibold leading-[1.2]">{{ $t('setup.whatsapp.which') }}</p>
    <label
      v-for="opt in [
        { value: true, title: $t('setup.whatsapp.coexTitle'), text: $t('setup.whatsapp.coexText'), id: 'coex' },
        { value: false, title: $t('setup.whatsapp.newTitle'), text: $t('setup.whatsapp.newText'), id: 'new' }
      ]"
      :key="opt.id"
      :data-testid="`wa-option-${opt.id}`"
      :class="[
        'flex cursor-pointer items-start gap-[14px] rounded-[12px]',
        coexistence === opt.value
          ? 'border-2 border-[#10b981] bg-emerald-500/10 p-[16px] light:border-[#047857] light:bg-[#F0FDF8]'
          : 'border border-white/[0.12] p-[16px] light:border-[#E5E7EB]'
      ]"
    >
      <input
        v-model="coexistence"
        type="radio"
        name="wa-number"
        :value="opt.value"
        class="mb-0 me-[3px] ms-[5px] mt-[3px] h-[18px] w-[18px] flex-none accent-[#047857]"
      />
      <span>
        <span class="block text-[15px] font-semibold leading-[1.2]">{{ opt.title }}</span>
        <span class="mt-[4px] block text-[14px] leading-normal text-white/60 light:text-[#4B5563]">{{ opt.text }}</span>
      </span>
    </label>
    <button
      type="button"
      class="flex h-[52px] items-center justify-center gap-[10px] rounded-[10px] bg-[#0861F2] text-[16px] leading-[24px] font-semibold text-white transition-colors hover:bg-[#0752cc] disabled:cursor-not-allowed disabled:opacity-60"
      :disabled="isConnectingFB"
      data-testid="wa-facebook"
      @click="launchWhatsAppSignup(coexistence)"
    >
      <Loader2 v-if="isConnectingFB" class="h-[20px] w-[20px] animate-spin" />
      <svg v-else width="20" height="20" viewBox="0 0 24 24" fill="#FFFFFF" aria-hidden="true"><path d="M24 12.07C24 5.44 18.63.07 12 .07S0 5.44 0 12.07C0 18.06 4.39 23.02 10.13 23.92v-8.38H7.08v-3.47h3.05V9.43c0-3.01 1.79-4.67 4.53-4.67 1.31 0 2.69.24 2.69.24v2.95h-1.51c-1.49 0-1.96.93-1.96 1.87v2.25h3.33l-.53 3.47h-2.8v8.38C19.61 23.02 24 18.06 24 12.07z" /></svg>
      {{ isConnectingFB ? $t('setup.whatsapp.connecting') : $t('setup.whatsapp.continueFacebook') }}
    </button>
  </div>

  <StepFooter back :later="!(justConnected || props.state.whatsapp_connected)" @back="emit('back')" @later="emit('next')" />
</template>
