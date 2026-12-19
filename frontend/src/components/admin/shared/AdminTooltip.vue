<template>
  <span class="ad-tooltip-anchor">
    <button
      ref="trigger"
      class="ad-tooltip-trigger"
      type="button"
      :aria-label="label"
      :aria-expanded="open"
      :aria-describedby="open ? tooltipId : undefined"
      @click="toggle"
      @keydown.esc.stop.prevent="close"
    >
      <AdminIcon name="help" :size="17" />
    </button>
    <Teleport to="body">
      <Transition name="ad-tooltip">
        <div
          v-if="open"
          :id="tooltipId"
          ref="popup"
          class="ad-tooltip-popup"
          role="tooltip"
          :style="popupStyle"
        >
          <slot />
        </div>
      </Transition>
    </Teleport>
  </span>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, ref } from 'vue'
import AdminIcon from './AdminIcon.vue'

const props = defineProps({
  label: { type: String, default: 'Показать подсказку' },
  maxWidth: { type: Number, default: 320 },
})

const open = ref(false)
const trigger = ref(null)
const popup = ref(null)
const positioned = ref(false)
const coords = ref({ left: 16, top: 16, width: 280 })
const tooltipId = `admin-tooltip-${Math.random().toString(36).slice(2, 10)}`
const popupStyle = computed(() => ({
  left: `${coords.value.left}px`,
  top: `${coords.value.top}px`,
  width: `${coords.value.width}px`,
  visibility: positioned.value ? 'visible' : 'hidden',
}))

function positionPopup() {
  if (!trigger.value || !popup.value) return
  const rect = trigger.value.getBoundingClientRect()
  const margin = 16
  const width = Math.min(props.maxWidth, window.innerWidth - margin * 2)
  const left = Math.max(margin, Math.min(rect.left, window.innerWidth - width - margin))
  const height = popup.value.offsetHeight
  let top = rect.bottom + 8
  if (top + height > window.innerHeight - margin)
    top = Math.max(margin, rect.top - height - 8)
  coords.value = { left, top, width }
  positioned.value = true
}

function onOutsidePointer(event) {
  if (trigger.value?.contains(event.target) || popup.value?.contains(event.target)) return
  close()
}

function onDocumentKeydown(event) {
  if (event.key === 'Escape') close()
}

function updatePosition() {
  if (open.value) positionPopup()
}

function stopListening() {
  document.removeEventListener('pointerdown', onOutsidePointer, true)
  document.removeEventListener('keydown', onDocumentKeydown)
  window.removeEventListener('resize', updatePosition)
  window.removeEventListener('scroll', updatePosition, true)
}

function close() {
  if (!open.value) return
  open.value = false
  positioned.value = false
  stopListening()
}

async function toggle() {
  if (open.value) return close()
  open.value = true
  positioned.value = false
  await nextTick()
  positionPopup()
  document.addEventListener('pointerdown', onOutsidePointer, true)
  document.addEventListener('keydown', onDocumentKeydown)
  window.addEventListener('resize', updatePosition)
  window.addEventListener('scroll', updatePosition, true)
}

onBeforeUnmount(stopListening)
</script>

<style scoped>
.ad-tooltip-anchor{display:inline-flex;flex:none;vertical-align:middle}
.ad-tooltip-trigger{display:grid;place-items:center;width:28px;height:28px;padding:0;border:0;border-radius:50%;background:transparent;color:var(--admin-kit-muted);cursor:pointer;transition:color 150ms ease,background-color 150ms ease}
.ad-tooltip-trigger:hover,.ad-tooltip-trigger:focus-visible,.ad-tooltip-trigger[aria-expanded="true"]{color:var(--admin-kit-text);background:rgba(174,177,214,.1)}
.ad-tooltip-popup{position:fixed;z-index:2000;box-sizing:border-box;max-height:min(50vh,320px);overflow:auto;padding:12px 14px;border:1px solid #45464f;border-radius:12px;background:#202127;box-shadow:0 12px 28px rgba(0,0,0,.48);color:var(--admin-kit-text);font-size:13px;line-height:1.55;overscroll-behavior:contain}
.ad-tooltip-enter-active,.ad-tooltip-leave-active{transition:opacity 120ms ease,transform 120ms ease}
.ad-tooltip-enter-from,.ad-tooltip-leave-to{opacity:0;transform:translateY(-3px)}
@media(prefers-reduced-motion:reduce){.ad-tooltip-enter-active,.ad-tooltip-leave-active{transition:none}}
</style>
