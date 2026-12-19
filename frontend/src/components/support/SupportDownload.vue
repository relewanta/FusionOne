<template>
  <span v-if="target" class="support-download" :class="{ 'is-icon': iconOnly }">
    <a
      :href="target.href"
      download
      target="_blank"
      rel="noopener noreferrer"
      :aria-label="label"
      :title="label"
      :aria-busy="busy"
      :aria-disabled="busy || undefined"
      @click="download"
    >
      <span v-if="!iconOnly" class="support-document-icon"
        ><AppIcon name="file-text" :size="23"
      /></span>
      <span v-if="!iconOnly" class="support-document-info"
        ><strong>{{ fileName || 'Вложение' }}</strong
        ><small
          >{{ sizeLabel }}{{ busy ? 'Подготавливаем…' : 'Скачать' }}</small
        ></span
      >
      <AppIcon
        :name="busy ? 'spinner' : 'download'"
        :size="19"
        :class="{ 'support-spin': busy }"
      />
    </a>
    <small v-if="error" class="support-download-error" role="alert"
      >Не удалось скачать. Нажмите ещё раз.</small
    >
    <span class="support-sr-only" role="status">{{ status }}</span>
  </span>
</template>
<script setup>
import { computed, ref, watch, onBeforeUnmount } from 'vue'
import api from '@/api/client.js'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import {
  supportDownloadTarget,
  validSupportDownloadLink,
} from '@/utils/supportDownload.js'
import { formatFileSize } from '@/utils/supportPhoto.js'
const props = defineProps({
  src: { type: String, required: true },
  label: { type: String, default: 'Скачать файл' },
  iconOnly: Boolean,
  fileName: String,
  fileSize: Number,
})
const target = computed(() => supportDownloadTarget(props.src, location.origin))
const sizeLabel = computed(() =>
  props.fileSize > 0 ? formatFileSize(props.fileSize) + ' · ' : '',
)
const busy = ref(false),
  error = ref(false),
  status = ref('')
let controller
function reset() {
  controller?.abort()
  busy.value = error.value = false
  status.value = ''
}
watch(() => props.src, reset)
async function download(event) {
  if (busy.value) {
    event.preventDefault()
    return
  }
  error.value = false
  const app = window.Telegram?.WebApp
  if (!app?.initData || !target.value?.privatePath) return
  event.preventDefault()
  controller?.abort()
  busy.value = true
  status.value = 'Подготавливаем скачивание…'
  controller = new AbortController()
  const attempt = controller,
    path = target.value.privatePath
  try {
    const { data } = await api.get(path.replace(/^\/api/, ''), {
      params: { download: 'link' },
      signal: attempt.signal,
    })
    if (attempt.signal.aborted) return
    const url = validSupportDownloadLink(data?.url, location.origin, path)
    if (!url) throw new Error('Invalid download URL')
    if (
      app.downloadFile &&
      (!app.isVersionAtLeast || app.isVersionAtLeast('8.0')) &&
      url.startsWith('https:')
    ) {
      try {
        status.value = 'Подтвердите скачивание в Telegram'
        app.downloadFile(
          { url, file_name: data.file_name || 'Вложение' },
          (result) => {
            if (!attempt.signal.aborted)
              status.value =
                result === 'cancelled'
                  ? 'Скачивание отменено'
                  : 'Скачивание запрошено'
          },
        )
        return
      } catch {
        /* Older bridges may expose an unsupported method. */
      }
    }
    if (app.openLink) app.openLink(url)
    else {
      const link = document.createElement('a')
      link.href = url
      link.download = data.file_name || ''
      link.target = '_blank'
      link.rel = 'noopener noreferrer'
      document.body.append(link)
      link.click()
      link.remove()
    }
    status.value = 'Скачивание запрошено'
  } catch {
    if (!attempt.signal.aborted) {
      error.value = true
      status.value = ''
    }
  } finally {
    if (!attempt.signal.aborted) busy.value = false
  }
}
onBeforeUnmount(reset)
</script>
<style scoped>
.support-download {
  display: inline-flex;
  align-items: center;
  flex-wrap: wrap;
  min-width: 0;
  color: inherit;
}
.support-download a {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 7px;
  min-height: 44px;
  padding: 5px 8px;
  border-radius: 9px;
  color: inherit;
  text-decoration: none;
  font-family: inherit;
  font-size: 12px;
  font-weight: 500;
  line-height: 1.4;
}
.support-download a:hover {
  background: #ffffff10;
}
.support-download a:focus-visible {
  outline: 2px solid #c7e7fc;
  outline-offset: -2px;
}
.support-download.is-icon a {
  width: 44px;
  padding: 0;
}
.support-download:not(.is-icon) {
  max-width: 100%;
}
.support-download:not(.is-icon) a {
  justify-content: flex-start;
  min-width: 0;
  width: 100%;
  padding: 4px 0;
  gap: 11px;
}
.support-document-icon {
  display: grid;
  place-items: center;
  width: 46px;
  height: 46px;
  border-radius: 50%;
  background: #8bc8ef1c;
  flex: none;
}
.support-document-info {
  min-width: 0;
  flex: 1;
}
.support-document-info strong {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 230px;
  font-size: 13px;
}
.support-document-info small {
  display: block;
  margin-top: 3px;
  opacity: 0.7;
  font-size: 11px;
}
.support-download-error {
  flex-basis: 100%;
  max-width: 220px;
  color: #f2b9b9;
  font-size: 11px;
}
.support-download [aria-disabled='true'] {
  opacity: 0.6;
  cursor: progress;
}
</style>
