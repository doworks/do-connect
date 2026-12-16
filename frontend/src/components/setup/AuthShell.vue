<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import BrandMark from './BrandMark.vue'
import LanguageToggle from './LanguageToggle.vue'
import { dirFor } from '@/lib/signup'
import { ui } from './styles'

// The frame of the sign-up and code pages: brand, language switch and a
// centred card, laid out right-to-left in Arabic.
const { locale } = useI18n()
const dir = computed(() => dirFor(locale.value))
</script>

<template>
  <div :dir="dir" :lang="locale" :class="[ui.page, 'flex flex-col']">
    <header class="flex items-center justify-between px-[20px] py-[20px] sm:px-[32px]">
      <BrandMark />
      <LanguageToggle />
    </header>
    <main class="flex flex-1 items-start justify-center px-[16px] pb-[48px] pt-[8px] sm:items-center sm:pt-[0px]">
      <div :class="[ui.card, 'w-full max-w-[480px] p-[24px] sm:p-[32px]']">
        <slot />
      </div>
    </main>
  </div>
</template>
