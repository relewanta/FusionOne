<template>
  <div class="rw-hero-wave-background" aria-hidden="true">
    <LineWaves
      class-name="rw-hero-bg-canvas"
      color1="#788bcf"
      color2="#b2bfe3"
      color3="#c5dc63"
      :color-cycle-speed="0"
      :speed="reducedMotion ? 0 : 0.1"
      :line-count="36"
      :line-width="0.85"
      :glow="0.08"
      brightness="0.36"
      :highlight="0.1"
      :highlight-width="0.65"
      :warp-intensity="0.28"
      :warp-scale="0.9"
      :rotation="0"
      :edge-fade="0"
      :enable-mouse-interaction="false"
      :mouse-influence="0"
      :click-ripple="false"
      :intro="!reducedMotion"
      :light-mode="!isDark"
      opacity="0.48"
      :max-device-pixel-ratio="1"
    />
  </div>
</template>

<script setup>
import { defineAsyncComponent, onBeforeUnmount, onMounted, ref } from 'vue'
import { useFusionTheme } from '../../../composables/useFusionTheme'

const LineWaves = defineAsyncComponent(() => import('./LineWaves.vue'))
const { isDark } = useFusionTheme()
const reducedMotion = ref(false)
let motionQuery

function syncMotionPreference() {
  reducedMotion.value = Boolean(motionQuery?.matches)
}

onMounted(() => {
  motionQuery = window.matchMedia('(prefers-reduced-motion: reduce)')
  syncMotionPreference()
  motionQuery.addEventListener?.('change', syncMotionPreference)
})

onBeforeUnmount(() => {
  motionQuery?.removeEventListener?.('change', syncMotionPreference)
})
</script>
