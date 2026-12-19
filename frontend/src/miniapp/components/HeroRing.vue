<template>
  <div class="hr" :class="`m-tone-${tone}`" :style="{ width: `${size}px`, height: `${size}px` }">
    <span class="hr-glow"></span>

    <svg class="hr-svg" :viewBox="`0 0 ${size} ${size}`" fill="none" aria-hidden="true">
      <defs>
        <linearGradient :id="gid" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" :stop-color="colors[0]" />
          <stop offset="1" :stop-color="colors[1]" />
        </linearGradient>
      </defs>
      <circle :cx="c" :cy="c" :r="r" stroke="rgba(255,255,255,0.07)" :stroke-width="sw" />
      <circle
        v-if="hasProgress"
        class="hr-arc"
        :cx="c" :cy="c" :r="r"
        :stroke="`url(#${gid})`"
        :stroke-width="sw"
        stroke-linecap="round"
        :stroke-dasharray="circ"
        :stroke-dashoffset="offset"
        :transform="`rotate(-90 ${c} ${c})`"
      />
      <circle v-else :cx="c" :cy="c" :r="r" :stroke="`url(#${gid})`" :stroke-width="sw / 3" opacity="0.55" />
    </svg>

    <div class="hr-center">
      <template v-if="value !== null">
        <span class="hr-num" :style="{ fontSize: `${size * 0.3}px` }">{{ shown }}</span>
        <span v-if="caption" class="hr-cap">{{ caption }}</span>
      </template>
      <AppIcon v-else :name="icon" :size="size * 0.27" weight="duotone" />
    </div>
  </div>
</template>

<script>
let uid = 0
</script>

<script setup>
import { ref, computed, onMounted, watch } from 'vue'
import AppIcon from './AppIcon.vue'

const props = defineProps({
  icon: { type: String, default: 'shield-check' },
  tone: { type: String, default: 'blue' },
  size: { type: Number, default: 200 },
  // Доля 0…1: рисует дугу «сколько осталось». null — просто кольцо с иконкой.
  progress: { type: Number, default: null },
  // Число в центре (например, дни). null — показываем иконку.
  value: { type: Number, default: null },
  caption: { type: String, default: '' },
})

const PALETTE = {
  blue: ['#5B8CFF', '#8B7BFF'],
  emerald: ['#34D3A0', '#2DD4E0'],
  amber: ['#F5B14A', '#F58B4A'],
  rose: ['#F2667A', '#E879F9'],
  violet: ['#9682FF', '#E879F9'],
  slate: ['#8A91A3', '#6B7385'],
}
const colors = computed(() => PALETTE[props.tone] || PALETTE.blue)

const gid = `ring-grad-${++uid}`
const sw = computed(() => Math.max(6, props.size * 0.05))
const c = computed(() => props.size / 2)
const r = computed(() => (props.size - sw.value) / 2 - 1)
const circ = computed(() => 2 * Math.PI * r.value)
const hasProgress = computed(() => props.progress !== null)

// Дуга рисуется один раз при появлении, дальше плавно следует за значением.
const ready = ref(false)
const offset = computed(() => {
  const p = ready.value ? Math.min(1, Math.max(0.02, props.progress ?? 0)) : 0
  return circ.value * (1 - p)
})

// Число в центре плавно «докручивается» от 0.
const shown = ref(0)
const countTo = (to) => {
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) { shown.value = to; return }
  const from = shown.value
  const start = performance.now()
  const dur = 700
  const tick = (now) => {
    const t = Math.min(1, (now - start) / dur)
    const eased = 1 - Math.pow(1 - t, 3)
    shown.value = Math.round(from + (to - from) * eased)
    if (t < 1) requestAnimationFrame(tick)
  }
  requestAnimationFrame(tick)
}

onMounted(() => {
  requestAnimationFrame(() => { ready.value = true })
  if (props.value !== null) countTo(props.value)
})
watch(() => props.value, (v) => { if (v !== null) countTo(v) })
</script>

<style scoped>
.hr {
  --c: 91 140 255;
  position: relative;
  margin: 0 auto;
  flex-shrink: 0;
  display: flex;
  align-items: center;
  justify-content: center;
}
.hr-glow {
  position: absolute;
  inset: 18%;
  border-radius: 9999px;
  background: radial-gradient(circle, rgb(var(--c) / 0.22), transparent 70%);
  filter: blur(20px);
}
.hr-svg { position: absolute; inset: 0; width: 100%; height: 100%; }
.hr-arc { transition: stroke-dashoffset 1.3s cubic-bezier(0.22, 1, 0.36, 1) 0.15s; }

.hr-center {
  position: relative;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: center;
  color: rgb(var(--c));
}
.hr-num {
  font-weight: 800;
  line-height: 1;
  letter-spacing: -0.03em;
  color: #fff;
  font-variant-numeric: tabular-nums;
}
.hr-cap {
  margin-top: 6px;
  font-size: 12px;
  font-weight: 600;
  color: var(--m-muted, #8A91A3);
}

@media (prefers-reduced-motion: reduce) {
  .hr-arc { transition: none; }
}
</style>
