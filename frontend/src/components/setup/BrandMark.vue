<script setup lang="ts">
import { brand } from '@/lib/brand'
</script>

<template>
  <div class="flex items-center gap-[10px]">
    <img v-if="brand.logo" :src="brand.logo" alt="" class="h-[36px] w-[36px] rounded-[10px] object-contain" />
    <div v-else class="flex h-[36px] w-[36px] items-center justify-center rounded-[10px] bg-[#047857]">
      <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="#FFFFFF" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z" /></svg>
    </div>
    <span class="text-[18px] leading-[1.2] font-bold">{{ brand.name }}</span>
  </div>
</template>
