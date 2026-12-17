<script setup lang="ts">
defineProps<{ title: string; subtitle?: string }>()
</script>

<template>
  <div>
    <h1 class="mb-[10px] text-[28px] font-bold leading-[1.2] tracking-[-0.01em] sm:text-[34px]" data-testid="step-title">{{ title }}</h1>
    <p v-if="subtitle" class="m-[0px] text-[16px] leading-[1.55] text-white/60 light:text-[#4B5563] sm:text-[17px]">{{ subtitle }}</p>
  </div>
</template>
