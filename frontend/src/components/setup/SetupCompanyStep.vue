<script setup lang="ts">
import { ref, computed, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Loader2, Stethoscope, GraduationCap, ShoppingBag, Building2 } from 'lucide-vue-next'
import StepHeading from './StepHeading.vue'
import { ui } from './styles'
import { saveOnboarding, type Industry, type OnboardingState } from '@/lib/signup'
import { sortedCountries, guessCountry, browserTimeZone, zoneForCountry, allTimeZones } from '@/lib/countries'

const props = defineProps<{ state: OnboardingState }>()
const emit = defineEmits<{ saved: [state: OnboardingState] }>()
const { t, locale } = useI18n()

const companyName = ref(props.state.company_name || '')
const country = ref(props.state.country || guessCountry())
const timezone = ref(props.state.timezone || browserTimeZone())
const industry = ref<Industry | ''>(props.state.industry || '')
const zoneTouched = ref(!!props.state.timezone)
const isSaving = ref(false)
const error = ref('')

const countries = computed(() => sortedCountries(locale.value))
const zones = computed(() => allTimeZones(timezone.value))

const industries = computed(() => [
  { value: 'clinic' as const, label: t('setup.company.clinic'), icon: Stethoscope },
  { value: 'school' as const, label: t('setup.company.school'), icon: GraduationCap },
  { value: 'retail' as const, label: t('setup.company.retail'), icon: ShoppingBag },
  { value: 'other' as const, label: t('setup.company.other'), icon: Building2 }
])

// Picking a country suggests its time zone until one is chosen by hand.
watch(country, c => {
  const zone = zoneForCountry(c)
  if (zone && !zoneTouched.value) timezone.value = zone
})

async function save() {
  error.value = ''
  if (!companyName.value.trim()) return (error.value = t('setup.company.needCompany'))
  if (!country.value) return (error.value = t('setup.company.needCountry'))
  if (!timezone.value) return (error.value = t('setup.company.needTimezone'))
  if (!industry.value) return (error.value = t('setup.company.needIndustry'))
  isSaving.value = true
  try {
    const s = await saveOnboarding({
      company_name: companyName.value.trim(),
      country: country.value,
      timezone: timezone.value,
      industry: industry.value
    })
    emit('saved', s)
  } catch (e: any) {
    error.value = e?.response?.data?.message || t('setup.saveFailed')
  } finally {
    isSaving.value = false
  }
}
</script>

<template>
  <StepHeading :title="$t('setup.company.title')" :subtitle="$t('setup.company.subtitle')" />

  <form :class="[ui.card, 'flex flex-col gap-[18px] p-[20px] sm:p-[24px]']" novalidate @submit.prevent="save">
    <div class="space-y-[6px]">
      <label for="setup-company" :class="ui.label">{{ $t('setup.company.companyName') }}</label>
      <input id="setup-company" v-model="companyName" :class="ui.input" type="text" maxlength="255" autocomplete="organization" />
    </div>
    <div class="grid gap-[18px] sm:grid-cols-2">
      <div class="space-y-[6px]">
        <label for="setup-country" :class="ui.label">{{ $t('setup.company.country') }}</label>
        <select id="setup-country" v-model="country" :class="ui.select" data-testid="country">
          <option value="" disabled>{{ $t('setup.company.countryPlaceholder') }}</option>
          <option v-for="c in countries" :key="c.code" :value="c.code">{{ c.name }}</option>
        </select>
      </div>
      <div class="space-y-[6px]">
        <label for="setup-timezone" :class="ui.label">{{ $t('setup.company.timezone') }}</label>
        <select id="setup-timezone" v-model="timezone" :class="ui.select" dir="ltr" data-testid="timezone" @change="zoneTouched = true">
          <option v-for="z in zones" :key="z" :value="z">{{ z.replace(/_/g, ' ') }}</option>
        </select>
      </div>
    </div>
    <p :class="[ui.muted, '-mt-[8px] text-[13px]']">{{ $t('setup.company.timezoneHint') }}</p>

    <fieldset class="space-y-[10px]">
      <legend :class="[ui.label, 'mb-[10px]']">{{ $t('setup.company.industry') }}</legend>
      <div class="grid grid-cols-1 gap-[10px] sm:grid-cols-2">
        <label
          v-for="opt in industries"
          :key="opt.value"
          :data-testid="`industry-${opt.value}`"
          :class="[
            'flex cursor-pointer items-center gap-[12px] rounded-[12px] has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-[#10b981]/40',
            industry === opt.value
              ? 'border-2 border-[#10b981] bg-emerald-500/10 p-[13px] light:border-[#047857] light:bg-[#F0FDF8]'
              : 'border border-white/[0.12] p-[14px] hover:bg-white/[0.03] light:border-[#E5E7EB] light:hover:bg-gray-50'
          ]"
        >
          <input v-model="industry" type="radio" name="industry" :value="opt.value" class="sr-only" />
          <component :is="opt.icon" class="h-[20px] w-[20px] flex-none text-emerald-400 light:text-[#047857]" />
          <span class="text-[15px] font-medium">{{ opt.label }}</span>
        </label>
      </div>
    </fieldset>

    <p v-if="error" :class="ui.error" role="alert" data-testid="company-error">{{ error }}</p>

    <button type="submit" :class="ui.primary" :disabled="isSaving" data-testid="company-continue">
      <Loader2 v-if="isSaving" class="h-[20px] w-[20px] animate-spin" />
      {{ $t('setup.continue') }}
    </button>
  </form>
</template>
