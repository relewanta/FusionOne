<template>
  <div
    class="support-file-task"
    :class="{
      'support-attachment': !!file,
      'support-upload': uploadVisible,
    }"
    :aria-busy="active"
  >
    <div
      class="support-task-icon"
      :class="{ 'is-indeterminate': active && percent === null }"
      :role="active ? 'progressbar' : 'img'"
      :aria-label="progressLabel"
      :aria-valuemin="active ? 0 : undefined"
      :aria-valuemax="active ? 100 : undefined"
      :aria-valuenow="active ? (percent ?? undefined) : undefined"
    >
      <svg viewBox="0 0 48 48" aria-hidden="true">
        <circle class="support-task-track" cx="24" cy="24" r="21" />
        <circle
          class="support-task-ring"
          cx="24"
          cy="24"
          r="21"
          pathLength="100"
          :style="{
            strokeDashoffset: active
              ? percent === null
                ? 75
                : 100 - percent
              : 100,
          }"
        />
      </svg>
      <span
        ><AppIcon
          :name="video ? 'video' : image ? 'image' : 'file-text'"
          :size="21"
      /></span>
    </div>
    <div class="support-task-content">
      <strong :title="filename">{{ filename }}</strong>
      <small>{{ detail }}</small>
    </div>
    <button
      v-if="file"
      type="button"
      :disabled="busy"
      aria-label="Убрать вложение"
      @click="$emit('remove')"
    >
      <AppIcon name="x" :size="18" />
    </button>
    <span class="support-sr-only" role="status">{{ status }}</span>
  </div>
</template>
<script setup>
import { computed } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { formatFileSize } from '@/utils/supportPhoto.js'
import { isSupportVideo } from '@/utils/supportUploadLimits.js'
const props = defineProps({
  file: Object,
  preparing: Boolean,
  busy: Boolean,
  upload: { type: Object, default: () => ({ phase: 'idle' }) },
})
defineEmits(['remove'])
const video = computed(() => isSupportVideo(props.file))
const image = computed(() => props.file?.type?.startsWith('image/'))
const active = computed(
  () =>
    props.preparing || ['uploading', 'processing'].includes(props.upload.phase),
)
const filename = computed(() => props.file?.name || 'Вложение')
const uploadVisible = computed(() =>
  ['uploading', 'processing'].includes(props.upload.phase),
)
const percent = computed(() =>
  props.upload.phase === 'uploading' && !props.preparing
    ? props.upload.percent
    : null,
)
const status = computed(() =>
  props.preparing
    ? 'Подготавливаем вложение…'
    : active.value
      ? 'Отправляем вложение…'
      : 'Вложение готово',
)
const progressLabel = computed(() =>
  active.value && !props.preparing
    ? 'Загрузка вложения'
    : 'Подготовка вложения',
)
const detail = computed(() =>
  props.file ? formatFileSize(props.file.size) : '',
)
</script>
<style scoped>
.support-file-task {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 7px 8px 7px 6px;
  margin: 0 0 8px;
  min-width: 0;
  border: 1px solid var(--chat-line);
  border-radius: 15px;
  color: var(--chat-text);
  background: #ffffff03;
}
.support-task-icon {
  flex: none;
  position: relative;
  width: 48px;
  height: 48px;
  color: var(--chat-accent);
}
.support-task-icon > svg {
  position: absolute;
  inset: 0;
  width: 48px;
  height: 48px;
  overflow: visible;
  transform: rotate(-90deg);
}
.support-task-icon circle {
  fill: none;
  stroke-width: 2.5;
}
.support-task-track {
  stroke: #cfe7fb18;
}
.support-task-ring {
  stroke: currentColor;
  stroke-dasharray: 100;
  stroke-linecap: round;
  transition: stroke-dashoffset 0.25s ease-out;
}
.support-task-icon > span {
  position: absolute;
  inset: 8px;
  display: grid;
  place-items: center;
  border-radius: 10px;
  background: #cfe7fb0b;
}
.is-indeterminate > svg {
  animation: support-task-turn 1.2s linear infinite;
}
.support-task-content {
  flex: 1;
  min-width: 0;
}
.support-task-content > strong {
  display: block;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  font-weight: 550;
  line-height: 1.5;
}
.support-task-content small {
  display: block;
  color: var(--chat-muted);
  font-size: 10px;
  line-height: 1.3;
  overflow-wrap: anywhere;
}
.support-file-task > button {
  display: grid;
  place-items: center;
  flex: none;
  width: 36px;
  height: 40px;
  border: 0;
  border-radius: 9px;
  background: transparent;
  color: var(--chat-muted);
  padding: 0;
}
.support-file-task > button:hover {
  background: #ffffff08;
}
@keyframes support-task-turn {
  to {
    transform: rotate(270deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .support-task-icon > svg {
    animation: none;
  }
  .support-task-ring {
    transition: none;
  }
}
</style>
