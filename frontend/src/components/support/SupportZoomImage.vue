<template>
  <div
    class="support-zoom"
    :class="{ 'support-zoom-expanded': expanded }"
    role="group"
    aria-label="Просмотр изображения"
  >
    <div
      ref="frame"
      class="support-zoom-frame"
      :class="{ 'is-zoomed': position.scale > 1, 'is-dragging': dragging }"
      :data-scale="position.scale.toFixed(3)"
      tabindex="0"
      aria-label="Масштабирование изображения"
      :aria-describedby="hintID"
      @keydown="keydown"
      @dblclick="doubleClick"
      @pointerdown="pointerDown"
      @pointermove="pointerMove"
      @pointerup="pointerEnd"
      @pointercancel="pointerEnd"
      @lostpointercapture="pointerEnd"
      @touchstart="touchStart"
      @touchmove="touchMove"
      @touchend="touchEnd"
      @touchcancel="touchCancel"
      @wheel="wheel"
    >
      <img
        :key="src + ':' + reloadKey"
        :src="src"
        :loading="expanded ? 'eager' : 'lazy'"
        decoding="async"
        alt="Изображение в переписке"
        draggable="false"
        :style="imageStyle"
        @load="loaded"
        @error="failed = true"
      />
      <div v-if="failed" class="support-zoom-state">
        <span>Не удалось загрузить изображение</span>
        <button type="button" @click="retry">
          Повторить загрузку изображения
        </button>
      </div>
      <span v-else-if="!ready" class="support-zoom-state" role="status">
        <AppIcon name="spinner" :size="28" class="support-spin" /><span
          class="support-sr-only"
          >Загружаем изображение…</span
        >
      </span>
    </div>
    <div class="support-zoom-tools" aria-label="Масштаб изображения">
      <SupportDownload v-if="!expanded" :src="src" label="Скачать изображение" icon-only />
      <button
        type="button"
        :disabled="!ready || position.scale <= 1"
        aria-label="Уменьшить изображение"
        @click="step(-1)"
      >
        <AppIcon name="minus" :size="18" />
      </button>
      <button
        type="button"
        class="support-zoom-reset"
        :disabled="!ready || position.scale <= 1"
        aria-label="Сбросить масштаб"
        @click="reset"
      >
        {{ Math.round(position.scale * 100) }}%
      </button>
      <button
        type="button"
        :disabled="!ready || position.scale >= geometry.maxScale - 0.01"
        aria-label="Увеличить изображение"
        @click="step(1)"
      >
        <AppIcon name="plus" :size="18" />
      </button>
      <button
        v-if="!expanded"
        type="button"
        aria-label="Открыть изображение"
        title="На весь экран"
        @click="$emit('open')"
      >
        <AppIcon name="expand" :size="18" />
      </button>
    </div>
    <span :id="hintID" class="support-sr-only"
      >Двойное нажатие или щипок увеличивают изображение. Увеличенное
      изображение можно перемещать. На клавиатуре: плюс, минус, стрелки; ноль —
      сброс.</span
    >
  </div>
</template>
<script setup>
import { ref, watch, useId } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SupportDownload from './SupportDownload.vue'
import { useMediaZoom } from '@/composables/useMediaZoom.js'
const props = defineProps({
  src: { type: String, required: true },
  expanded: Boolean,
})
const emit = defineEmits(['open', 'load'])
const frame = ref(null),
  ready = ref(false),
  failed = ref(false),
  reloadKey = ref(0),
  hintID = useId()
let naturalWidth = 0,
  naturalHeight = 0
const {
  position,
  geometry,
  dragging,
  mediaStyle: imageStyle,
  measure,
  reset,
  cancelGestures,
  step,
  doubleClick,
  pointerDown,
  pointerMove,
  pointerEnd,
  touchStart,
  touchMove,
  touchEnd,
  touchCancel,
  wheel,
  keydown,
} = useMediaZoom(frame, {
  dimensions: () => [naturalWidth, naturalHeight],
  enabled: () => ready.value && !failed.value,
})
function loaded(event) {
  naturalWidth = event.target.naturalWidth
  naturalHeight = event.target.naturalHeight
  failed.value = false
  ready.value = true
  measure()
  emit('load')
}
function clear() {
  reset()
  cancelGestures()
  ready.value = false
  failed.value = false
  naturalWidth = naturalHeight = 0
}
function retry() {
  clear()
  reloadKey.value++
}
watch(() => props.src, clear, { flush: 'sync' })
</script>
<style scoped>
.support-zoom {
  width: min(300px, calc(90vw - 56px));
  max-width: 100%;
  margin-bottom: 6px;
  overflow: hidden;
  border-radius: 11px;
  background: #101923;
  color: #eaf4ff;
}
.support-zoom-frame {
  width: 100%;
  aspect-ratio: 4 / 3;
  position: relative;
  overflow: hidden;
  touch-action: pan-y;
  outline-offset: -3px !important;
}
.support-zoom-frame.is-zoomed {
  touch-action: none;
  cursor: grab;
}
.support-zoom-frame.is-dragging {
  cursor: grabbing;
}
.support-zoom-frame img {
  position: absolute;
  top: 50%;
  left: 50%;
  max-width: none;
  max-height: none;
  object-fit: contain;
  user-select: none;
  -webkit-user-select: none;
  pointer-events: none;
  transition: transform 0.18s cubic-bezier(0.2, 0.7, 0.2, 1);
}
.support-zoom-frame.is-dragging img {
  transition: none;
}
.support-zoom-tools {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 2px;
  padding: 2px 4px;
  border-top: 1px solid #ffffff12;
}
.support-zoom-tools button {
  display: grid;
  place-items: center;
  width: 42px;
  height: 40px;
  min-width: 40px;
  border: 0;
  border-radius: 8px;
  padding: 0;
  background: transparent;
  color: #eaf4ff;
  cursor: pointer;
}
.support-zoom-tools .support-zoom-reset {
  width: auto;
  min-width: 58px;
  padding: 0 5px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.support-zoom-tools button:disabled {
  opacity: 0.4;
  cursor: default;
}
.support-zoom-tools button:not(:disabled):hover {
  background: #ffffff12;
}
.support-zoom-tools button:focus-visible,
.support-zoom-frame:focus-visible {
  outline: 2px solid #c7e7fc;
  outline-offset: -3px;
}
.support-zoom-state {
  position: absolute;
  inset: 0;
  display: flex;
  flex-direction: column;
  justify-content: center;
  align-items: center;
  gap: 12px;
  padding: 16px;
  font-size: 12px;
  text-align: center;
  color: #c2cedc;
  background: #101923;
}
.support-zoom-state button {
  border: 1px solid #ffffff28;
  border-radius: 9px;
  padding: 9px;
  min-height: 44px;
  color: #eaf4ff;
  background: #ffffff08;
}
.support-zoom-expanded {
  width: 100%;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  margin: 0;
  background: transparent;
}
.support-zoom-expanded .support-zoom-frame {
  flex: 1;
  min-height: 0;
  aspect-ratio: auto;
}
.support-zoom-expanded .support-zoom-tools {
  flex: none;
  padding: 8px 4px;
  border-top: 0;
}
@media (prefers-reduced-motion: reduce) {
  .support-zoom-frame img {
    transition: none;
  }
}
</style>
