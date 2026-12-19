<template>
  <AppIcon class="icon" :name="resolvedName" :weight="weight" />
</template>

<script setup>
import { computed } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'

const props = defineProps({
  name: { type: String, required: true },
  weight: { type: String, default: 'regular' },
})

const aliases = {
  arrow: 'arrow-right',
  'arrow-up': 'arrow-up-right',
  diagonal: 'arrow-up-right',
  down: 'chevron-down',
  close: 'x',
  device: 'devices',
  globe: 'globe',
  menu: 'menu',
  shield: 'shield',
  plus: 'plus',
}

const resolvedName = computed(() => aliases[props.name] || props.name)
</script>
