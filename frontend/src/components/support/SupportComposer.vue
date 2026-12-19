<template>
  <form class="support-composer" @submit.prevent="submit">
    <div
      v-if="templatesOpen && templates.length"
      class="support-templates"
      aria-label="Сохранённые ответы"
    >
      <button
        v-for="t in templates"
        :key="t.id"
        type="button"
        @click="apply(t.text)"
      >
        {{ t.title }}
      </button>
    </div>
    <div v-if="files.length > 1" class="support-attachment-count">
      <span>Вложения · {{ files.length }}</span>
      <button type="button" :disabled="busy" @click="clearFiles">
        Убрать все
      </button>
    </div>
    <TransitionGroup tag="div" name="support-queue" class="support-attachments">
      <SupportUploadTask
        v-for="item in files"
        :key="item.id"
        :data-file-id="item.id"
        :file="item.file"
        :preparing="item.preparing"
        :busy="busy"
        :upload="upload.fileID === item.id ? upload : idleUpload"
        @remove="removeFile(item.id)"
      />
    </TransitionGroup>
    <div
      v-if="error || fileError"
      class="support-feedback support-feedback-error"
      role="alert"
    >
      {{ error || fileError }}
    </div>
    <div class="support-composer-row">
      <button
        type="button"
        class="support-icon-button"
        aria-label="Прикрепить файл"
        :disabled="busy || disabled"
        @click="fileInput.click()"
      >
        <AppIcon name="plus" :size="23" />
      </button>
      <button
        v-if="templates.length"
        type="button"
        class="support-icon-button support-template-toggle"
        aria-label="Выбрать шаблон ответа"
        :aria-expanded="templatesOpen"
        :disabled="busy || disabled"
        @click="templatesOpen = !templatesOpen"
      >
        <AppIcon name="file-text" :size="20" />
      </button>
      <input
        ref="fileInput"
        type="file"
        hidden
        multiple
        accept=".jpg,.jpeg,.png,.webp,.mp4,.mov,.pdf,.zip,.rar,.txt"
        @change="selectFile"
      />
      <label class="support-sr-only" :for="inputID">{{ label }}</label>
      <div class="support-composer-field">
        <textarea
          :id="inputID"
          ref="input"
          :value="modelValue"
          rows="1"
          maxlength="4096"
          :placeholder="placeholder"
          :disabled="disabled"
          @input="$emit('update:modelValue', $event.target.value)"
          @keydown.ctrl.enter.prevent="submit"
          @keydown.meta.enter.prevent="submit"
        />
        <button
          type="submit"
          class="support-send"
          :aria-label="sendLabel"
          :disabled="
            busy || disabled || preparing || (!modelValue.trim() && !files.length)
          "
        >
          <AppIcon
            :name="busy || preparing ? 'spinner' : 'arrow-up'"
            :size="21"
            :class="{ 'support-spin': busy || preparing }"
          />
        </button>
      </div>
    </div>
    <div class="support-composer-note">
      <span v-if="!files.length" role="status">{{
        busy ? 'Отправляем сообщение…' : 'До 10 файлов · видео до 100 МБ'
      }}</span
      ><span v-if="modelValue.length > 3500"
        >{{ modelValue.length }} / 4096</span
      ><span v-else class="support-key-hint">Ctrl / ⌘ + Enter — отправить</span>
    </div>
  </form>
</template>
<script setup>
import { ref, computed, watch, nextTick, onBeforeUnmount, useId } from 'vue'
import { prepareSupportPhoto } from '@/utils/supportPhoto.js'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SupportUploadTask from './SupportUploadTask.vue'
import {
  isSupportVideo,
  supportFileLimit,
} from '@/utils/supportUploadLimits.js'
import {
  SUPPORT_BATCH_COUNT,
  SUPPORT_BATCH_BYTES,
} from '@/utils/supportBatch.js'
import './support.css'
const props = defineProps({
  modelValue: { type: String, default: '' },
  files: { type: Array, default: () => [] },
  busy: Boolean,
  disabled: Boolean,
  error: String,
  upload: { type: Object, default: () => ({ phase: 'idle' }) },
  label: { type: String, default: 'Ваше сообщение' },
  placeholder: { type: String, default: 'Сообщение…' },
  sendLabel: { type: String, default: 'Отправить' },
  templates: { type: Array, default: () => [] },
})
const emit = defineEmits(['update:modelValue', 'update:files', 'submit'])
const input = ref(null),
  fileInput = ref(null),
  fileError = ref(''),
  templatesOpen = ref(false),
  inputID = useId()
const idleUpload = { phase: 'idle' }
const preparing = computed(() => props.files.some((item) => item.preparing))
let preparation,
  preparingID,
  worker = false,
  disposed = false
function removeFile(id) {
  if (props.busy) return
  if (id === preparingID) preparation?.abort()
  emit(
    'update:files',
    props.files.filter((item) => item.id !== id),
  )
}
function clearFiles() {
  if (props.busy) return
  preparation?.abort()
  emit('update:files', [])
  fileError.value = ''
}
function resize() {
  const el = input.value
  if (!el) return
  el.style.height = '0px'
  el.style.height = Math.min(el.scrollHeight, 124) + 'px'
}
watch(
  () => props.modelValue,
  () => nextTick(resize),
  { immediate: true },
)
async function selectFile(event) {
  const picked = Array.from(event.target.files || [])
  event.target.value = ''
  if (props.busy || props.disabled || !picked.length) return
  const next = [...props.files],
    problems = []
  let bytes = next.reduce((sum, item) => sum + item.originalSize, 0)
  for (const file of picked) {
    if (!file.size) {
      problems.push('Пустой файл нельзя отправить.')
      continue
    }
    if (file.size > supportFileLimit(file)) {
      problems.push(
        isSupportVideo(file)
          ? 'Видео должно быть не больше 100 МБ.'
          : 'Фото и файлы должны быть не больше 20 МБ.',
      )
      continue
    }
    if (next.length >= SUPPORT_BATCH_COUNT) {
      problems.push('Можно прикрепить до 10 файлов.')
      break
    }
    if (bytes + file.size > SUPPORT_BATCH_BYTES) {
      problems.push('Общий размер вложений — до 200 МБ.')
      continue
    }
    bytes += file.size
    next.push({
      id: crypto.randomUUID(),
      file,
      originalSize: file.size,
      preparing: true,
    })
  }
  fileError.value = [...new Set(problems)].join(' ')
  emit('update:files', next)
  await nextTick()
  processQueue()
}
async function processQueue() {
  if (worker || disposed) return
  worker = true
  try {
    while (!disposed) {
      const item = props.files.find((entry) => entry.preparing)
      if (!item) break
      const controller = new AbortController()
      preparation = controller
      preparingID = item.id
      let timedOut = false
      const timeout = setTimeout(() => {
        timedOut = true
        controller.abort()
      }, 8000)
      try {
        let result
        try {
          result = isSupportVideo(item.file)
            ? { file: item.file }
            : await prepareSupportPhoto(item.file, {
                signal: controller.signal,
              })
        } catch (error) {
          if (controller.signal.aborted && !timedOut) {
            await nextTick()
            continue
          }
          result = { file: item.file }
        }
        if (disposed) break
        emit(
          'update:files',
          props.files.map((entry) =>
            entry.id === item.id
              ? { ...entry, file: result.file, preparing: false }
              : entry,
          ),
        )
        await nextTick()
      } finally {
        clearTimeout(timeout)
      }
    }
  } finally {
    worker = false
    preparation = null
    preparingID = null
  }
}
function capture(id) {
  const node = fileInput.value
    ?.closest('form')
    ?.querySelector(`[data-file-id="${CSS.escape(id)}"] .support-task-icon`)
  if (!node) return null
  const rect = node.getBoundingClientRect(),
    area = node.closest('.support-attachments').getBoundingClientRect()
  if (
    rect.bottom < area.top ||
    rect.top > area.bottom ||
    rect.top > innerHeight
  )
    return null
  return { rect: rect.toJSON(), node: node.cloneNode(true) }
}
watch(
  () => props.files,
  () => {
    if (!worker && props.files.some((item) => item.preparing))
      nextTick(processQueue)
  },
  { immediate: true },
)
defineExpose({ capture })
function apply(text) {
  emit('update:modelValue', text)
  templatesOpen.value = false
  nextTick(() => input.value?.focus())
}
function submit() {
  if (
    !props.busy &&
    !props.disabled &&
    !preparing.value &&
    (props.modelValue.trim() || props.files.length)
  )
    emit('submit')
}
onBeforeUnmount(() => {
  disposed = true
  preparation?.abort()
})
</script>
