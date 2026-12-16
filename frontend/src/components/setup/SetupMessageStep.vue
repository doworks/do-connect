<script setup lang="ts">
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, Smartphone, Link2 } from 'lucide-vue-next'
import StepHeading from './StepHeading.vue'
import StepFooter from './StepFooter.vue'
import { ui } from './styles'
import { api } from '@/services/api'
import { dialCode } from '@/lib/countries'
import type { OnboardingState } from '@/lib/signup'

const props = defineProps<{ state: OnboardingState }>()
const emit = defineEmits<{ back: []; connect: []; finish: [] }>()
const { t } = useI18n()

const isLoading = ref(true)
const accountName = ref('')
const dial = dialCode(props.state.country)
const phone = ref(dial ? `+${dial} ` : '+')
const isSending = ref(false)
const error = ref('')
const sentTo = ref('')

onMounted(async () => {
  try {
    const res = await api.get('/accounts')
    const accounts: any[] = res.data?.data?.accounts || []
    const account = accounts.find(a => a.is_default_outgoing) || accounts[0]
    accountName.value = account?.name || ''
  } catch {
    accountName.value = ''
  } finally {
    isLoading.value = false
  }
})

async function send() {
  error.value = ''
  const digits = phone.value.replace(/[^\d]/g, '')
  if (digits.length < 8 || digits.length > 15) {
    error.value = t('setup.message.invalidPhone')
    return
  }
  isSending.value = true
  try {
    // Meta's hello_world template comes with every new number; fetch it
    // into the template list first. If that fails the send says why.
    await api.post('/templates/sync', { whatsapp_account: accountName.value }).catch(() => undefined)
    await api.post('/messages/template', {
      phone_number: digits,
      template_name: 'hello_world',
      language: 'en_US',
      account_name: accountName.value
    })
    sentTo.value = '+' + digits
  } catch (e: any) {
    error.value = t('setup.message.failed', { reason: e?.response?.data?.message || e?.message || '' })
  } finally {
    isSending.value = false
  }
}
</script>

<template>
  <StepHeading :title="$t('setup.message.title')" :subtitle="$t('setup.message.subtitle')" />

  <div v-if="isLoading" :class="[ui.card, 'flex items-center justify-center p-[40px]']">
    <Loader2 class="h-[20px] w-[20px] animate-spin text-white/50 light:text-[#6B7280]" />
  </div>

  <!-- No number yet -->
  <div v-else-if="!accountName" :class="[ui.card, 'flex flex-col gap-[18px] p-[20px] sm:p-[24px]']" data-testid="msg-need-whatsapp">
    <div class="flex items-start gap-[14px]">
      <Link2 class="mt-[2px] h-[24px] w-[24px] flex-none text-amber-400 light:text-[#B45309]" />
      <div>
        <p class="m-[0px] text-[15px] font-semibold">{{ $t('setup.message.needWhatsappTitle') }}</p>
        <p class="m-[0px] mt-[4px] text-[14px] leading-normal text-white/60 light:text-[#4B5563]">{{ $t('setup.message.needWhatsappText') }}</p>
      </div>
    </div>
    <button type="button" :class="ui.primary" data-testid="msg-connect" @click="emit('connect')">{{ $t('setup.message.goToStep2') }}</button>
  </div>

  <!-- Sent -->
  <div v-else-if="sentTo" :class="[ui.card, 'flex flex-col items-center gap-[18px] p-[24px] text-center sm:p-[32px]']" data-testid="msg-sent">
    <div class="flex h-[56px] w-[56px] items-center justify-center rounded-full bg-emerald-500/15 light:bg-[#D1FAE5]">
      <Smartphone class="h-[28px] w-[28px] text-emerald-400 light:text-[#047857]" />
    </div>
    <div>
      <p class="m-[0px] text-[20px] leading-[28px] font-bold">{{ $t('setup.message.checkPhoneTitle') }}</p>
      <i18n-t keypath="setup.message.checkPhoneText" tag="p" class="m-[0px] mt-[8px] text-[15px] leading-normal text-white/60 light:text-[#4B5563]">
        <template #phone><bdi dir="ltr" class="font-semibold text-white light:text-[#111827]">{{ sentTo }}</bdi></template>
      </i18n-t>
    </div>
    <button type="button" :class="[ui.primary, 'w-full']" data-testid="msg-inbox" @click="emit('finish')">{{ $t('setup.message.goInbox') }}</button>
  </div>

  <!-- Number field -->
  <form v-else :class="[ui.card, 'flex flex-col gap-[18px] p-[20px] sm:p-[24px]']" novalidate @submit.prevent="send">
    <div class="space-y-[6px]">
      <label for="setup-phone" :class="ui.label">{{ $t('setup.message.phone') }}</label>
      <input id="setup-phone" v-model="phone" :class="ui.input" type="tel" dir="ltr" inputmode="tel" autocomplete="tel" data-testid="msg-phone" />
      <p :class="[ui.muted, 'text-[13px]']">{{ $t('setup.message.phoneHint') }}</p>
    </div>
    <p v-if="error" :class="ui.error" role="alert" data-testid="msg-error">{{ error }}</p>
    <button type="submit" :class="ui.primary" :disabled="isSending" data-testid="msg-send">
      <Loader2 v-if="isSending" class="h-[20px] w-[20px] animate-spin" />
      {{ $t('setup.message.send') }}
    </button>
  </form>

  <StepFooter back :later="!sentTo" @back="emit('back')" @later="emit('finish')" />
</template>
