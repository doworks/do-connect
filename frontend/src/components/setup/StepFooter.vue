<script setup lang="ts">
import { ui } from './styles'

// "Back" on one side, "I'll do this later" on the other, as in the design.
defineProps<{ back?: boolean; later?: boolean }>()
defineEmits<{ back: []; later: [] }>()
</script>

<template>
  <div class="flex items-center justify-between leading-[1.2]">
    <a v-if="back" href="#" :class="ui.link" data-testid="step-back" @click.prevent="$emit('back')">{{ $t('setup.back') }}</a>
    <span v-else />
    <a v-if="later" href="#" :class="ui.quietLink" data-testid="step-later" @click.prevent="$emit('later')">{{ $t('setup.later') }}</a>
  </div>
</template>
