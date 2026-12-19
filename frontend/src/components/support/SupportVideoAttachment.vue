<template>
  <div class="support-video-attachment">
    <div class="support-video-preview">
      <video
        ref="video"
        :src="src"
        playsinline
        preload="metadata"
        @loadedmetadata="loaded"
        @timeupdate="sync"
        @play="paused = false"
        @pause="paused = true"
        @ended="paused = true"
        @error="failed = true"
      />
      <button
        class="support-video-surface"
        type="button"
        aria-label="Открыть видео"
        @click="open"
      />
      <span v-if="duration" class="support-video-duration">{{
        clock(duration)
      }}</span>
      <span v-if="failed" class="support-video-state" role="status"
        >Не удалось воспроизвести видео</span
      >
      <span v-else-if="!ready" class="support-video-wait" role="status"
        ><AppIcon name="spinner" :size="27" class="support-spin" /><span
          class="support-sr-only"
          >Загружаем видео…</span
        ></span
      >
      <button
        v-else
        class="support-video-play"
        :class="{ 'is-playing': !paused }"
        type="button"
        :aria-label="
          paused
            ? 'Воспроизвести видео в сообщении'
            : 'Приостановить видео в сообщении'
        "
        @click="togglePlayback"
      >
        <AppIcon :name="paused ? 'play' : 'pause'" :size="25" />
      </button>
    </div>
    <div class="support-video-actions">
      <SupportDownload :src="src" label="Скачать видео" icon-only />
      <span v-if="fileSize" class="support-video-size">{{
        formatFileSize(fileSize)
      }}</span>
      <button
        type="button"
        aria-label="Открыть видео на весь экран"
        @click="open"
      >
        <AppIcon name="expand" :size="16" /> На весь экран
      </button>
    </div>
  </div>
</template>
<script setup>
import { ref, onBeforeUnmount } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SupportDownload from './SupportDownload.vue'
import { formatFileSize } from '@/utils/supportPhoto.js'
const props = defineProps({
  src: { type: String, required: true },
  fileName: String,
  fileSize: Number,
})
const emit = defineEmits(['open', 'load'])
const video = ref(null),
  failed = ref(false),
  ready = ref(false),
  paused = ref(true),
  duration = ref(0)
function clock(value) {
  const seconds = Math.floor(value || 0)
  return Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0')
}
function sync() {
  duration.value = Number.isFinite(video.value?.duration)
    ? video.value.duration
    : 0
}
function loaded() {
  ready.value = true
  sync()
  emit('load')
}
async function togglePlayback() {
  const media = video.value
  if (!media || !ready.value || failed.value) return
  if (!media.paused) media.pause()
  else {
    try {
      await media.play()
    } catch {
      paused.value = true
    }
  }
}
function open() {
  const source = video.value
  if (!source) return
  const state = {
    src: props.src,
    currentTime: source.currentTime || 0,
    playing: !source.paused && !source.ended,
    muted: source.muted,
    volume: source.volume,
    fileName: props.fileName,
  }
  source.pause()
  emit('open', {
    ...state,
    restore(result) {
      if (!source.isConnected || source.getAttribute('src') !== state.src)
        return
      if (Number.isFinite(source.duration))
        source.currentTime = Math.min(result.currentTime, source.duration)
      source.muted = result.muted
      if (result.playing) source.play().catch(() => {})
    },
  })
}
onBeforeUnmount(() => {
  video.value?.pause()
  video.value?.removeAttribute('src')
  video.value?.load()
})
</script>
<style scoped>
.support-video-attachment {
  width: min(300px, calc(90vw - 56px));
  max-width: 100%;
  margin-bottom: 6px;
  background: #101923;
  color: #eaf4ff;
  border-radius: 11px;
  overflow: hidden;
}
.support-video-preview {
  position: relative;
  aspect-ratio: 16 / 10;
  overflow: hidden;
  background: #0c141e;
}
.support-video-attachment video {
  display: block;
  width: 100%;
  height: 100%;
  max-height: none;
  border-radius: 0;
  object-fit: contain;
}
.support-video-surface {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  border: 0;
  background: transparent;
  cursor: pointer;
}
.support-video-duration {
  position: absolute;
  top: 9px;
  left: 9px;
  padding: 3px 7px;
  background: #07101ba6;
  border-radius: 15px;
  font-size: 11px;
  pointer-events: none;
}
.support-video-play,
.support-video-wait {
  position: absolute;
  left: 50%;
  top: 50%;
  transform: translate(-50%, -50%);
  width: 54px;
  height: 54px;
  border-radius: 50%;
  border: 1px solid #ffffff26;
  background: #152334c9;
  color: #f0f7ff;
  display: grid;
  place-items: center;
  cursor: pointer;
}
.support-video-play.is-playing {
  left: 12px;
  top: auto;
  bottom: 10px;
  width: 36px;
  height: 36px;
  transform: none;
}
.support-video-play.is-playing svg {
  width: 18px;
}
.support-video-state {
  position: absolute;
  inset: 25px;
  display: grid;
  place-items: center;
  text-align: center;
  font-size: 12px;
  pointer-events: none;
}
.support-video-attachment button:focus-visible {
  outline: 2px solid #c7e7fc;
  outline-offset: -3px;
}
.support-video-actions {
  display: flex;
  justify-content: flex-end;
  align-items: center;
  min-height: 40px;
  gap: 8px;
  padding: 0 8px;
}
.support-video-actions > :first-child {
  margin-right: auto;
}
.support-video-size {
  font-size: 11px;
  opacity: 0.7;
  white-space: nowrap;
  flex: none;
}
.support-video-actions button {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  min-height: 40px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: inherit;
  font-size: 12px;
  padding: 4px 6px;
  white-space: nowrap;
}
.support-video-actions a {
  color: inherit;
  margin-right: auto;
  font-size: 12px;
}
.support-video-actions button:hover {
  background: #ffffff10;
}
</style>
