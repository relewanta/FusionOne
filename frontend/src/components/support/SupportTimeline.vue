<template>
  <div class="support-history-wrap">
    <div
      ref="scroller"
      class="support-history"
      role="log"
      aria-label="Сообщения"
      aria-live="polite"
      aria-relevant="additions"
      :aria-busy="loading"
      @scroll.passive="track"
    >
      <button
        v-if="hasMore"
        type="button"
        class="support-history-more"
        :disabled="loadingMore"
        @click="loadOlder"
      >
        {{ loadingMore ? 'Загружаем…' : 'Предыдущие сообщения' }}
      </button>
      <p v-if="loading && !messages.length" class="support-state" role="status" aria-live="polite">
        <AppIcon name="spinner" :size="18" class="support-spin" />
        Загружаем переписку…
      </p>
      <div v-else-if="!messages.length && !error" class="support-welcome">
        <span class="support-welcome-icon"
          ><AppIcon name="message" :size="26"
        /></span>
        <strong>{{ emptyTitle }}</strong>
        <p>{{ emptyText }}</p>
      </div>
      <template v-for="(message, index) in messages" :key="message.id">
        <div v-if="dayChanged(index)" class="support-day">
          <time :datetime="message.created_at">{{
            dayLabel(message.created_at)
          }}</time>
        </div>
        <article
          class="support-message"
          :data-message-id="message.id"
          :class="{
            'support-message-own': message.sender_type === ownType,
            'support-message-grouped': grouped(index),
          }"
        >
          <span v-if="!grouped(index)" class="support-author">{{
            message.sender_type === ownType
              ? ownType === 'admin'
                ? message.sender_name || 'Оператор'
                : 'Вы'
              : ownType === 'user'
                ? 'Поддержка'
                : message.sender_name || 'Клиент'
          }}</span>
          <div class="support-bubble">
            <SupportZoomImage
              v-if="mediaURL(message) && message.media_type === 'photo'"
              :key="conversationKey + ':' + message.id"
              :src="mediaURL(message)"
              @open="previewImage = mediaURL(message)"
              @load="settle"
            />
            <SupportVideoAttachment
              v-else-if="mediaURL(message) && message.media_type === 'video'"
              :src="mediaURL(message)"
              :key="conversationKey + ':video:' + message.id"
              :file-name="message.media_file_name"
              :file-size="message.media_file_size"
              @load="settle"
              @open="previewVideo = $event"
            />
            <SupportDownload
              v-else-if="mediaURL(message)"
              :src="mediaURL(message)"
              :file-name="message.media_file_name"
              :file-size="message.media_file_size"
              class="support-file"
            />
            <p v-if="message.text">
              {{ message.text }}
            </p>
            <time
              class="support-message-time"
              :datetime="message.created_at"
              :title="new Date(message.created_at).toLocaleString('ru-RU')"
              >{{ clock(message.created_at) }}</time
            >
          </div>
        </article>
      </template>
    </div>
    <button
      v-if="!pinned && messages.length"
      type="button"
      class="support-jump"
      @click="bottom(true)"
    >
      {{ newCount ? `Новые сообщения · ${newCount}` : 'К последним сообщениям' }}
    </button>
    <div
      v-if="error"
      class="support-feedback support-feedback-error"
      role="alert"
    >
      <span>{{ error }}</span
      ><button type="button" @click="$emit('retry')">Повторить</button>
    </div>
    <SupportImageViewer v-model="previewImage" />
    <SupportVideoViewer v-model="previewVideo" />
  </div>
</template>
<script setup>
import {
  ref,
  shallowRef,
  watch,
  nextTick,
  onMounted,
  onBeforeUnmount,
} from 'vue'
import SupportImageViewer from './SupportImageViewer.vue'
import SupportZoomImage from './SupportZoomImage.vue'
import SupportVideoAttachment from './SupportVideoAttachment.vue'
import SupportVideoViewer from './SupportVideoViewer.vue'
import SupportDownload from './SupportDownload.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import './support.css'
const props = defineProps({
  messages: { type: Array, default: () => [] },
  ownType: { type: String, default: 'user' },
  loading: Boolean,
  error: String,
  hasMore: Boolean,
  loadingMore: Boolean,
  active: { type: Boolean, default: true },
  conversationKey: String,
  emptyTitle: { type: String, default: 'Здравствуйте!' },
  emptyText: {
    type: String,
    default:
      'Расскажите, что не получается. Можно приложить скриншот — так нам будет проще помочь.',
  },
})
const emit = defineEmits(['read', 'retry', 'older'])
const previewImage = ref(''),
  scroller = ref(null),
  pinned = ref(true),
  newCount = ref(0)
const previewVideo = shallowRef(null)
const motions = new Set()
function arrive(id, origin) {
  bottom()
  const bubble = scroller.value?.querySelector(
    `[data-message-id="${CSS.escape(String(id))}"] .support-bubble`,
  )
  if (
    !props.active ||
    document.hidden ||
    !bubble ||
    matchMedia('(prefers-reduced-motion: reduce)').matches ||
    typeof bubble.animate !== 'function'
  )
    return
  const run = (element, keyframes, options, cleanup = () => {}) => {
    const animation = element.animate(keyframes, options)
    const release = () => {
      cleanup()
      motions.delete(stop)
    }
    const stop = () => {
      animation.cancel()
      release()
    }
    motions.add(stop)
    animation.finished.then(release, release)
  }
  const target = (
    bubble.querySelector(
      '.support-zoom-frame,.support-video-preview,.support-document-icon',
    ) || bubble
  ).getBoundingClientRect()
  run(
    bubble,
    [
      { opacity: 0, transform: 'translateY(18px) scale(.96)' },
      { opacity: 1, transform: 'none' },
    ],
    {
      duration: 230,
      delay: origin ? 90 : 0,
      easing: 'cubic-bezier(.23,1,.32,1)',
      fill: 'backwards',
    },
  )
  if (!origin?.node || !origin.rect?.width) return
  const source = origin.rect,
    dx = target.x + target.width / 2 - source.x - source.width / 2,
    dy = target.y + target.height / 2 - source.y - source.height / 2
  const ghost = origin.node
  ghost.dataset.supportFlight = 'true'
  ghost.setAttribute('aria-hidden', 'true')
  Object.assign(ghost.style, {
    position: 'fixed',
    left: source.x + 'px',
    top: source.y + 'px',
    width: source.width + 'px',
    height: source.height + 'px',
    zIndex: 290,
    pointerEvents: 'none',
    borderRadius: '50%',
    background: '#233345',
    color: '#cfe7fb',
    margin: 0,
    willChange: 'transform,opacity',
  })
  ghost.querySelectorAll('svg').forEach((svg) => {
    svg.style.animation = 'none'
  })
  document.body.append(ghost)
  run(
    ghost,
    [
      { transform: 'translate3d(0,0,0) scale(1)', opacity: 1 },
      {
        transform: `translate3d(${dx * 0.45}px,${dy * 0.6 - 18}px,0) scale(.94)`,
        opacity: 0.9,
        offset: 0.55,
      },
      { transform: `translate3d(${dx}px,${dy}px,0) scale(.68)`, opacity: 0 },
    ],
    { duration: 280, easing: 'cubic-bezier(.23,1,.32,1)' },
    () => ghost.remove(),
  )
}
let resizeObserver,
  loadingOlder = false,
  previousHeight = 0,
  previousTop = 0,
  seen = 0,
  lastClientHeight = 0
function mediaURL(m) {
  const raw = m.media_file_id
  if (!raw) return ''
  try {
    const u = new URL(raw, location.origin)
    return ['https:', 'http:'].includes(u.protocol) ? u.href : ''
  } catch {
    return ''
  }
}
function clock(d) {
  return new Date(d).toLocaleTimeString('ru-RU', {
    hour: '2-digit',
    minute: '2-digit',
  })
}
function day(d) {
  return new Date(d).toLocaleDateString('ru-RU')
}
function dayChanged(i) {
  return (
    !i ||
    day(props.messages[i].created_at) !== day(props.messages[i - 1].created_at)
  )
}
function dayLabel(d) {
  const date = new Date(d),
    today = new Date(),
    yesterday = new Date()
  yesterday.setDate(today.getDate() - 1)
  return day(d) === day(today)
    ? 'Сегодня'
    : day(d) === day(yesterday)
      ? 'Вчера'
      : date.toLocaleDateString('ru-RU', {
          day: 'numeric',
          month: 'long',
          ...(date.getFullYear() !== today.getFullYear()
            ? { year: 'numeric' }
            : {}),
        })
}
function grouped(i) {
  const a = props.messages[i - 1],
    b = props.messages[i]
  return (
    a &&
    a.sender_type === b.sender_type &&
    a.sender_id === b.sender_id &&
    !dayChanged(i) &&
    new Date(b.created_at) - new Date(a.created_at) < 300000
  )
}
function read() {
  if (!props.active || document.hidden || !pinned.value || props.loading) return
  const el = scroller.value
  if (!el || !el.clientHeight) return
  const id = Number(props.messages.at(-1)?.id || 0)
  if (id > seen) {
    seen = id
    emit('read', id)
  }
}
function track() {
  const el = scroller.value
  if (!el) return
  if (
    lastClientHeight &&
    el.clientHeight !== lastClientHeight &&
    pinned.value
  ) {
    lastClientHeight = el.clientHeight
    bottom()
    return
  }
  lastClientHeight = el.clientHeight
  pinned.value = el.scrollHeight - el.clientHeight - el.scrollTop < 40
  if (pinned.value) {
    newCount.value = 0
    read()
  }
}
function bottom(smooth = false) {
  const el = scroller.value
  if (!el) return
  el.scrollTo({
    top: el.scrollHeight,
    behavior:
      smooth && !matchMedia('(prefers-reduced-motion: reduce)').matches
        ? 'smooth'
        : 'instant',
  })
  lastClientHeight = el.clientHeight
  pinned.value = el.scrollHeight - el.clientHeight - el.scrollTop < 40
  if (pinned.value) {
    newCount.value = 0
    read()
  }
}
function settle() {
  if (pinned.value) nextTick(() => bottom())
}
function loadOlder() {
  const el = scroller.value
  loadingOlder = true
  previousHeight = el.scrollHeight
  previousTop = el.scrollTop
  emit('older')
}
watch(
  () => props.messages,
  async (next, old) => {
    const oldLast = old?.at(-1)?.id
    const incoming = oldLast
      ? next.filter(
          (message) =>
            message.id > oldLast && message.sender_type !== props.ownType,
        )
      : []
    await nextTick()
    if (loadingOlder) {
      const el = scroller.value
      if (!el) return
      el.scrollTop = previousTop + el.scrollHeight - previousHeight
      loadingOlder = false
      return
    }
    if (pinned.value) {
      const newestIncoming = incoming.at(-1)
      if (newestIncoming && props.active && !document.hidden)
        arrive(newestIncoming.id)
      else bottom()
    } else if (oldLast)
      newCount.value += next.filter(
        (m) => m.id > oldLast && m.sender_type !== props.ownType,
      ).length
  },
)
watch(
  () => props.loadingMore,
  (loading) => {
    if (!loading)
      nextTick(() => {
        if (loadingOlder) {
          const el = scroller.value
          if (!el) return
          el.scrollTop = previousTop + el.scrollHeight - previousHeight
          loadingOlder = false
        }
      })
  },
)
watch(
  () => props.conversationKey,
  () => {
    for (const stop of [...motions]) stop()
    previewImage.value = ''
    previewVideo.value = null
    ;((seen = 0), (lastClientHeight = 0))
    pinned.value = true
    newCount.value = 0
    nextTick(() => bottom())
  },
)
watch(
  () => [props.loading, props.active],
  () =>
    nextTick(() => {
      if (pinned.value) bottom()
    }),
)
function visible() {
  if (!document.hidden) read()
}
onMounted(() => {
  document.addEventListener('visibilitychange', visible)
  resizeObserver = new ResizeObserver(settle)
  if (scroller.value) resizeObserver.observe(scroller.value)
  nextTick(() => bottom())
})
onBeforeUnmount(() => {
  for (const stop of [...motions]) stop()
  document.removeEventListener('visibilitychange', visible)
  resizeObserver?.disconnect()
})
defineExpose({ bottom, arrive })
</script>
