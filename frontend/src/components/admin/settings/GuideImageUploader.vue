<template>
  <div class="guide-image-uploader">
    <input
      ref="input"
      type="file"
      tabindex="-1"
      accept="image/jpeg,image/png,image/webp"
      multiple
      class="upload-input"
      aria-label="Выбрать изображения для инструкции"
      :disabled="busy || disabled"
      @change="select"
    />
    <button
      type="button"
      class="ad-button ad-secondary"
      :disabled="busy || disabled"
      @click="input?.click()"
    >
      <AdminIcon name="plus" :size="17" />Добавить изображения
    </button>
    <p v-if="!busy && !error" class="ad-caption">
      Статичные JPG, PNG или WebP до 20 МБ. Можно выбрать до 5 файлов.
      Изображения появятся в тексте у курсора.
    </p>
    <div
      v-if="busy"
      class="guide-image-progress"
      role="status"
      aria-label="Добавляем изображение"
    >
      <span
        class="image-progress-ring"
        :class="{ 'is-indeterminate': phase !== 'uploading' }"
        :role="phase === 'uploading' ? 'progressbar' : undefined"
        aria-label="Загрузка изображения"
        :aria-valuenow="phase === 'uploading' ? progress : undefined"
        :aria-valuemin="phase === 'uploading' ? 0 : undefined"
        :aria-valuemax="phase === 'uploading' ? 100 : undefined"
        ><svg viewBox="0 0 36 36" aria-hidden="true">
          <circle cx="18" cy="18" r="15" class="ring-track" />
          <circle
            cx="18"
            cy="18"
            r="15"
            class="ring-value"
            :style="{
              strokeDashoffset:
                94.25 * (1 - (phase === 'uploading' ? progress : 22) / 100),
            }"
          /></svg
        ><AdminIcon name="file" :size="17"
      /></span>
      <span
        ><strong>{{ queue[0]?.file.name }}</strong
        ><small
          >{{
            phase === 'uploading'
              ? 'Добавляем изображение… ' + progress + '%'
              : 'Добавляем изображение…'
          }}{{ queue.length > 1 ? ` · ещё ${queue.length - 1}` : '' }}</small
        ></span
      ><button type="button" @click="cancel">Отменить</button>
    </div>
    <div v-if="error" class="guide-image-error" role="alert">
      <p>{{ error }}</p>
      <div>
        <button
          v-if="queue.length"
          type="button"
          class="ad-button ad-secondary"
          @click="run"
        >
          Повторить</button
        ><button
          v-if="queue.length"
          type="button"
          class="ad-button ad-secondary"
          @click="skip"
        >
          Убрать файл
        </button>
      </div>
    </div>
    <p
      v-if="added && !busy && !error"
      class="guide-image-success"
      role="status"
    >
      {{
        added === 1
          ? 'Изображение добавлено в текст.'
          : `Добавлено изображений: ${added}.`
      }}
      Сохраните конфигурацию, чтобы обновить статью.
    </p>
  </div>
</template>
<script setup>
import { ref, onBeforeUnmount } from 'vue'
import { adminSettingsApi } from '@/api'
import { prepareGuideImage } from '@/utils/guideImage'
import AdminIcon from '../shared/AdminIcon.vue'
const props = defineProps({ disabled: Boolean })
const emit = defineEmits(['uploaded', 'busy-change'])
const input = ref(null),
  queue = ref([]),
  busy = ref(false),
  progress = ref(0),
  phase = ref('preparing'),
  error = ref(''),
  added = ref(0)
let controller,
  alive = true
function select(event) {
  if (props.disabled || busy.value) return
  const files = [...event.target.files]
  event.target.value = ''
  if (!files.length) return
  queue.value = []
  error.value = ''
  added.value = 0
  if (files.length > 5) {
    error.value = 'Выберите не более 5 изображений за один раз.'
    return
  }
  queue.value = files.map((file) => ({
    file,
    id: crypto.randomUUID(),
    prepared: null,
  }))
  added.value = 0
  run()
}
async function run() {
  if (props.disabled || busy.value || !queue.value.length) return
  busy.value = true
  emit('busy-change', true)
  error.value = ''
  controller = new AbortController()
  const signal = controller.signal
  try {
    while (queue.value.length) {
      const item = queue.value[0]
      phase.value = 'preparing'
      progress.value = 0
      if (!item.prepared)
        item.prepared = await prepareGuideImage(item.file, signal)
      if (signal.aborted) return
      phase.value = 'uploading'
      const form = new FormData()
      form.append('file', item.prepared)
      const { data } = await adminSettingsApi.uploadGuideImage(
        form,
        item.id,
        (event) => {
          if (signal.aborted) return
          progress.value = Math.min(
            100,
            Math.round(
              (event.loaded / (event.total || item.prepared.size)) * 100,
            ),
          )
          if (progress.value === 100) phase.value = 'saving'
        },
        signal,
      )
      if (signal.aborted || !alive) return
      if (
        !data?.image ||
        !/^\/api\/web\/guide-images\/[a-f0-9-]{36}$/.test(data.url)
      )
        throw Error('Сервер не подтвердил загрузку. Повторите попытку.')
      emit('uploaded', { ...data.image, url: data.url, name: item.file.name })
      added.value++
      queue.value.shift()
    }
  } catch (e) {
    if (!signal.aborted && alive)
      error.value =
        e.message || 'Не удалось добавить изображение. Повторите попытку.'
  } finally {
    busy.value = false
    if (alive) emit('busy-change', false)
  }
}
function cancel() {
  controller?.abort()
  queue.value = []
  error.value = ''
}
function skip() {
  queue.value.shift()
  error.value = ''
  if (queue.value.length) run()
}
onBeforeUnmount(() => {
  alive = false
  controller?.abort()
  emit('busy-change', false)
})
</script>
<style scoped>
.guide-image-uploader {
  display: grid;
  gap: 12px;
  min-width: 0;
}
.guide-image-uploader > .ad-button {
  justify-self: start;
}
.upload-input {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip-path: inset(50%);
}
.guide-image-progress {
  display: flex;
  gap: 12px;
  align-items: center;
  padding: 15px;
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  border-radius: var(--admin-kit-radius-md, 12px);
  background: rgba(255, 255, 255, 0.025);
  min-width: 0;
}
.image-progress-ring {
  position: relative;
  flex: none;
  display: grid;
  place-items: center;
  width: 40px;
  height: 40px;
  color: var(--admin-kit-accent, var(--ad-blue));
}
.image-progress-ring > svg:first-child {
  position: absolute;
  inset: 0;
  transform: rotate(-90deg);
}
.image-progress-ring circle {
  fill: none;
  stroke-width: 2;
}
.ring-track {
  stroke: var(--admin-kit-line, var(--ad-line));
}
.ring-value {
  stroke: var(--admin-kit-accent, var(--ad-blue));
  stroke-dasharray: 94.25;
  transition: stroke-dashoffset 0.15s linear;
}
.is-indeterminate > svg:first-child {
  animation: guide-ring-spin 1s linear infinite;
}
.guide-image-progress > span:nth-child(2) {
  flex: 1;
  min-width: 0;
}
.guide-image-progress strong {
  display: block;
  font-size: 13px;
  font-weight: 500;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.guide-image-progress small {
  display: block;
  font-size: 11px;
  color: var(--admin-kit-muted, var(--ad-muted));
  margin-top: 5px;
}
.guide-image-progress > button {
  font-size: 12px;
  color: var(--admin-kit-text, var(--ad-text));
  min-height: 44px;
}
.guide-image-error {
  border: 1px solid #e29b9b35;
  background: #e29b9b08;
  padding: 14px;
  border-radius: 13px;
  color: #edbfc3;
  font-size: 13px;
  line-height: 1.6;
}
.guide-image-error > div {
  display: flex;
  gap: 8px;
  margin-top: 12px;
  flex-wrap: wrap;
}
.guide-image-success {
  font-size: 12px;
  line-height: 1.7;
  color: #b9d8c8;
}
@keyframes guide-ring-spin {
  to {
    transform: rotate(270deg);
  }
}
@media (prefers-reduced-motion: reduce) {
  .is-indeterminate > svg:first-child {
    animation: none;
  }
  .ring-value {
    transition: none;
  }
}
@media (max-width: 400px) {
  .guide-image-progress {
    padding: 12px;
    gap: 9px;
  }
  .guide-image-progress > button {
    font-size: 11px;
  }
}
</style>
