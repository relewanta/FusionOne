<template>
  <span class="fusion-brand-identity">{{ displayName }}</span>
</template>

<script setup>
import { computed, toValue } from 'vue'
import { useBranding } from '@/composables/useBranding'
import { productBrandName } from '@/features/landing/model/content'

const props = defineProps({
  name: { type: [String, Object], default: '' },
})

const branding = useBranding()
const displayName = computed(() => {
  const name = String(toValue(props.name) || branding.name.value)
    .replace(/\s*[·—]\s*Preview$/i, '')
    .trim()
  return productBrandName(name)
})
</script>

<style scoped>
.fusion-brand-identity {
  display: inline-flex;
  min-width: 0;
  align-items: center;
  font-family: 'Russo One', 'Arial Narrow', sans-serif;
  font-weight: 400;
  letter-spacing: -0.045em;
  text-transform: uppercase;
  white-space: nowrap;
}
</style>
