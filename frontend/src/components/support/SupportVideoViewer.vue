<template>
  <Teleport to="body">
    <div
      v-if="modelValue"
      class="support-video-backdrop"
      :style="viewport"
      @click.self="close"
    >
      <section
        ref="panel"
        role="dialog"
        aria-modal="true"
        aria-label="Видео в переписке"
        tabindex="-1"
        class="support-video-dialog"
      >
        <header class="support-video-header">
          <strong :title="modelValue.fileName">{{
            modelValue.fileName || 'Видео'
          }}</strong>
          <SupportDownload
            :src="modelValue.src"
            label="Скачать видео"
            icon-only
          />
          <button
            v-if="fullscreenAvailable"
            type="button"
            aria-label="Режим полного экрана"
            @click="fullscreen"
          >
            <AppIcon name="expand" :size="20" />
          </button>
          <button type="button" aria-label="Закрыть видео" @click="close">
            <AppIcon name="x" :size="23" />
          </button>
        </header>
        <div
          ref="frame"
          class="support-video-frame"
          :class="{ 'is-zoomed': position.scale > 1, 'is-dragging': dragging }"
          :data-scale="position.scale.toFixed(3)"
          tabindex="0"
          aria-label="Масштабирование видео"
          :aria-describedby="hintID"
          @keydown="keydown"
          @keydown.space.prevent="togglePlayback"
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
          <video
            ref="video"
            :key="modelValue.src"
            :src="modelValue.src"
            :style="mediaStyle"
            playsinline
            preload="metadata"
            @loadedmetadata="loaded"
            @timeupdate="syncTime"
            @durationchange="syncTime"
            @play="paused = false"
            @pause="paused = true"
            @ended="paused = true"
            @error="failed = true"
          />
          <div v-if="failed" class="support-video-state" role="status">
            Не удалось воспроизвести видео.
            <SupportDownload
              :src="modelValue.src"
              label="Скачать и открыть отдельно"
              :file-name="modelValue.fileName"
            />
          </div>
          <span v-else-if="!ready" class="support-video-state" role="status"
            >Загружаем видео…</span
          >
          <button
            v-else-if="paused"
            class="support-video-center"
            :class="{ 'is-inactive': position.scale > 1 }"
            :aria-hidden="position.scale > 1"
            :tabindex="position.scale > 1 ? -1 : 0"
            type="button"
            aria-label="Воспроизвести видео"
            @click.stop="togglePlayback"
          >
            <AppIcon name="play" :size="28" />
          </button>
        </div>
        <div class="support-video-controls">
          <div class="support-video-seek">
            <span>{{ clock(currentTime) }}</span>
            <input
              type="range"
              min="0"
              :max="duration || 0"
              step="0.1"
              :value="currentTime"
              :disabled="!ready || failed || !duration"
              aria-label="Перемотка видео"
              :aria-valuetext="clock(currentTime) + ' из ' + clock(duration)"
              @input="seek"
            />
            <span>{{ clock(duration) }}</span>
          </div>
          <div class="support-video-toolbar">
            <button
              type="button"
              :aria-label="paused ? 'Начать воспроизведение' : 'Пауза'"
              :disabled="!ready || failed"
              @click="togglePlayback"
            >
              <AppIcon :name="paused ? 'play' : 'pause'" :size="20" />
            </button>
            <button
              type="button"
              :aria-label="muted ? 'Включить звук' : 'Выключить звук'"
              :disabled="!ready || failed"
              @click="toggleMute"
            >
              <AppIcon :name="muted ? 'volume-off' : 'volume'" :size="20" />
            </button>
            <span class="support-video-tools-gap" />
            <button
              type="button"
              aria-label="Уменьшить видео"
              :disabled="!ready || failed || position.scale <= 1"
              @click="step(-1)"
            >
              <AppIcon name="minus" :size="19" />
            </button>
            <button
              type="button"
              class="support-video-reset"
              aria-label="Сбросить масштаб видео"
              :disabled="!ready || failed || position.scale <= 1"
              @click="reset"
            >
              {{ Math.round(position.scale * 100) }}%
            </button>
            <button
              type="button"
              aria-label="Увеличить видео"
              :disabled="
                !ready || failed || position.scale >= geometry.maxScale
              "
              @click="step(1)"
            >
              <AppIcon name="plus" :size="19" />
            </button>
          </div>
        </div>
        <span :id="hintID" class="support-sr-only"
          >Щипок или двойное нажатие увеличивают видео. Увеличенный кадр можно
          перемещать. Клавиши: плюс, минус, ноль, стрелки. Пробел —
          воспроизведение или пауза.</span
        >
      </section>
    </div>
  </Teleport>
</template>
<script setup>
import { ref, watch, computed, useId, onBeforeUnmount } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SupportDownload from './SupportDownload.vue'
import { useMediaZoom } from '@/composables/useMediaZoom.js'
import { useOverlay } from '@/composables/useOverlay'
import { useSupportViewport } from '@/composables/useSupportViewport'
const props = defineProps({ modelValue: { type: Object, default: null } })
const emit = defineEmits(['update:modelValue'])
const panel = ref(null),
  frame = ref(null),
  video = ref(null),
  ready = ref(false),
  failed = ref(false),
  paused = ref(true),
  muted = ref(false),
  currentTime = ref(0),
  duration = ref(0)
const viewport = useSupportViewport(),
  hintID = useId()
const fullscreenAvailable = computed(() => !!document.fullscreenEnabled)
const {
  position,
  geometry,
  dragging,
  mediaStyle,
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
  dimensions: () => [
    video.value?.videoWidth || 0,
    video.value?.videoHeight || 0,
  ],
  enabled: () => ready.value && !failed.value,
  fitWidthOnZoom: false,
  maxScale: 6,
})
let generation = 0
function syncTime() {
  if (!video.value) return
  currentTime.value = video.value.currentTime || 0
  duration.value = Number.isFinite(video.value.duration)
    ? video.value.duration
    : 0
}
async function loaded() {
  const media = video.value,
    initial = props.modelValue,
    attempt = generation
  if (!media || !initial) return
  ready.value = true
  failed.value = false
  media.muted = initial.muted
  media.volume = initial.volume ?? 1
  muted.value = media.muted
  media.currentTime = Math.min(
    initial.currentTime || 0,
    Number.isFinite(media.duration) ? media.duration : 0,
  )
  syncTime()
  measure()
  if (initial.playing) {
    try {
      await media.play()
    } catch {
      /* A WebView may require another explicit play gesture. */
    }
    if (attempt !== generation) media.pause()
  }
}
async function togglePlayback() {
  const media = video.value
  if (!media || !ready.value || failed.value) return
  if (!media.paused) {
    media.pause()
    return
  }
  const attempt = generation
  try {
    await media.play()
  } catch {
    paused.value = true
  }
  if (attempt !== generation) media.pause()
}
function toggleMute() {
  if (video.value) {
    video.value.muted = !video.value.muted
    muted.value = video.value.muted
  }
}
function seek(event) {
  if (video.value && ready.value) {
    video.value.currentTime = Number(event.target.value)
    syncTime()
  }
}
function clock(value) {
  const seconds = Math.max(0, Math.floor(value || 0))
  return Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0')
}
async function fullscreen() {
  try {
    if (document.fullscreenElement === panel.value)
      await document.exitFullscreen()
    else await panel.value?.requestFullscreen()
  } catch {
    /* The viewport-filling player also works when a WebView denies native fullscreen. */
  }
}
function stop() {
  video.value?.pause()
  video.value?.removeAttribute('src')
  video.value?.load()
}
function close() {
  if (!props.modelValue) return
  const media = video.value
  const state = {
    currentTime: media?.currentTime || currentTime.value,
    playing: !!media && !media.paused && !media.ended,
    muted: media?.muted ?? muted.value,
  }
  media?.pause()
  props.modelValue.restore?.(state)
  if (document.fullscreenElement === panel.value)
    document.exitFullscreen().catch(() => {})
  emit('update:modelValue', null)
}
useOverlay(() => !!props.modelValue, panel, close)
watch(
  () => props.modelValue,
  (value) => {
    generation++
    stop()
    reset()
    cancelGestures()
    ready.value = failed.value = false
    paused.value = true
    currentTime.value = 0
    duration.value = 0
    document.body.classList.toggle('support-video-open', !!value)
  },
  { flush: 'pre', immediate: true },
)
onBeforeUnmount(() => {
  generation++
  stop()
  document.body.classList.remove('support-video-open')
})
</script>
<style>
body.modal-open.support-video-open {
  touch-action: auto;
}
.support-video-backdrop {
  position: fixed;
  inset-inline: 0;
  top: var(--support-top, 0px);
  height: var(--support-height, 100dvh);
  z-index: 280;
  background: #080d14fa;
  color: #eaf4ff;
  display: flex;
  justify-content: center;
}
.support-video-dialog {
  width: 100%;
  height: 100%;
  min-height: 0;
  display: flex;
  flex-direction: column;
  padding: max(8px, env(safe-area-inset-top))
    max(10px, env(safe-area-inset-right)) max(8px, env(safe-area-inset-bottom))
    max(10px, env(safe-area-inset-left));
  background: #080d14;
  outline: 0;
}
.support-video-dialog:fullscreen {
  height: 100%;
}
.support-video-header {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: none;
  padding-bottom: 8px;
}
.support-video-header strong {
  flex: 1;
  padding-left: 6px;
  font: 550 15px system-ui;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.support-video-dialog button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 44px;
  height: 44px;
  flex: none;
  padding: 0;
  border: 0;
  border-radius: 12px;
  color: #eaf4ff;
  background: transparent;
  font: inherit;
  cursor: pointer;
}
.support-video-dialog button:disabled {
  opacity: 0.35;
  cursor: default;
}
.support-video-dialog button:not(:disabled):hover {
  background: #ffffff10;
}
.support-video-dialog :is(button, a, input, [tabindex]):focus-visible {
  outline: 2px solid #c7e7fc;
  outline-offset: -3px;
}
.support-video-frame {
  position: relative;
  flex: 1;
  min-height: 0;
  overflow: hidden;
  border-radius: 8px;
  touch-action: pan-y;
}
.support-video-frame.is-zoomed {
  touch-action: none;
  cursor: grab;
}
.support-video-frame.is-dragging {
  cursor: grabbing;
}
.support-video-frame video {
  position: absolute;
  top: 50%;
  left: 50%;
  max-width: none;
  max-height: none;
  object-fit: contain;
  pointer-events: none;
  transition: transform 0.18s cubic-bezier(0.2, 0.7, 0.2, 1);
}
.support-video-frame.is-dragging video {
  transition: none;
}
.support-video-state {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-direction: column;
  gap: 12px;
  padding: 20px;
  font: 14px/1.5 system-ui;
  text-align: center;
}
.support-video-state a {
  color: #cfe7fb;
  padding: 10px;
}
.support-video-dialog .support-video-center {
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  width: 64px;
  height: 64px;
  border: 1px solid #ffffff30;
  border-radius: 50%;
  background: #152334dc;
}
.support-video-center.is-inactive {
  opacity: 0;
  pointer-events: none;
}
.support-video-controls {
  width: min(100%, 900px);
  margin: 0 auto;
  flex: none;
  padding: 8px 4px 0;
}
.support-video-seek {
  display: flex;
  align-items: center;
  gap: 10px;
  font: 12px system-ui;
  font-variant-numeric: tabular-nums;
  color: #b8c7d7;
}
.support-video-seek input {
  flex: 1;
  min-width: 0;
  min-height: 32px;
  accent-color: #cfe7fb;
  cursor: pointer;
}
.support-video-toolbar {
  display: flex;
  align-items: center;
  gap: 3px;
}
.support-video-tools-gap {
  flex: 1;
}
.support-video-dialog .support-video-reset {
  min-width: 59px;
  font: 12px system-ui;
  font-variant-numeric: tabular-nums;
}
@media (prefers-reduced-motion: reduce) {
  .support-video-frame video {
    transition: none;
  }
}
</style>
