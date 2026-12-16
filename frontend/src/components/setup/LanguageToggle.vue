<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { setLocale } from '@/i18n'
import { ui } from './styles'

// Switches between English and Arabic; shows the other language's name.
const { locale } = useI18n()
const other = computed(() => (locale.value === 'ar' ? 'en' : 'ar'))
const label = computed(() => (other.value === 'ar' ? 'العربية' : 'English'))
</script>

<template>
  <button type="button" :class="ui.outlineButton" :lang="other" data-testid="language-toggle" @click="setLocale(other)">{{ label }}</button>
</template>
