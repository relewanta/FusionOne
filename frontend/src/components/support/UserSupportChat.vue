<template>
  <Teleport to="body">
    <Transition name="support-dialog">
      <section
        v-if="modelValue"
        ref="panel"
        class="support-chat support-user-dialog"
        role="dialog"
        aria-modal="true"
        aria-label="Поддержка"
        tabindex="-1"
        :style="viewport"
      >
        <header class="support-chat-header">
          <button
            type="button"
            class="support-icon-button"
            :disabled="sending"
            aria-label="Назад из поддержки"
            @click="close"
          >
            <AppIcon name="x" :size="19" /></button
          ><span class="support-chat-avatar"
            ><AppIcon name="chat" :size="21"
          /></span>
          <div class="support-chat-heading">
            <strong>Поддержка</strong
            ><small>{{
              sending
                ? upload.phase === 'sent'
                  ? 'Обновляем переписку…'
                  : 'Отправляем сообщение…'
                : loading
                  ? 'Загружаем переписку…'
                  : error
                    ? 'Нет связи · повторите загрузку'
                    : 'Ответы сохраняются здесь'
            }}</small>
          </div>
          <button
            type="button"
            class="support-icon-button"
            :disabled="refreshing"
            :aria-busy="refreshing"
            aria-label="Обновить переписку"
            @click="refresh"
          >
            <AppIcon
              name="refresh"
              :size="19"
              :class="{ 'support-spin': refreshing }"
            />
          </button>
        </header>
        <SupportTimeline
          ref="timeline"
          :messages="messages"
          :loading="loading"
          :error="error"
          :active="modelValue"
          :has-more="hasMore"
          :loading-more="loadingMore"
          :conversation-key="userId"
          @retry="refresh"
          @read="markRead"
          @older="older"
        />
        <div
          v-if="state.ticket_status === 'closed'"
          class="support-closed-note"
        >
          Обращение закрыто. Новое сообщение начнёт новое обращение, история
          останется.
        </div>
        <p v-if="orderReference" class="support-closed-note" role="status">
          По заказу {{ orderReference }}
          <button
            type="button"
            :disabled="sending || hasPendingDraftRequest()"
            @click="orderReference = ''"
          >
            Убрать привязку
          </button>
        </p>
        <SupportComposer
          :key="userId"
          v-model="text"
          ref="composer"
          v-model:files="files"
          :busy="sending"
          :upload="upload"
          :error="sendError"
          @submit="send"
        />
      </section>
    </Transition>
  </Teleport>
</template>
<script setup>
import { ref, watch, nextTick, onBeforeUnmount } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { userApi } from '@/api'
import { useOverlay } from '@/composables/useOverlay'
import { useSupportViewport } from '@/composables/useSupportViewport'
import { useSupportInbox } from '@/composables/useSupportInbox'
import { useSupportUpload } from '@/composables/useSupportUpload'
import SupportTimeline from './SupportTimeline.vue'
import SupportComposer from './SupportComposer.vue'
import { supportBatch } from '@/utils/supportBatch.js'
import { mergeSupportMessages } from '@/utils/supportMessages.js'
import {
  safeSupportOrderID,
  supportMessageText,
  requireSupportCommit,
  requireSupportText,
} from '@/utils/supportOrder.js'
const props = defineProps({ modelValue: Boolean, userId: String }),
  emit = defineEmits(['update:modelValue'])
const panel = ref(null),
  timeline = ref(null),
  text = ref(''),
  orderReference = ref(''),
  files = ref([]),
  composer = ref(null),
  messages = ref([]),
  error = ref(''),
  sendError = ref(''),
  loading = ref(false),
  refreshing = ref(false),
  sending = ref(false),
  hasMore = ref(false),
  loadingMore = ref(false)
const viewport = useSupportViewport(),
  { state, stateError, refresh: refreshState } = useSupportInbox()
const { upload, begin: beginUpload, reset: resetUpload } = useSupportUpload()
let timer,
  epoch = 0,
  readThrough = 0,
  reading = false,
  disposed = false,
  bodyOverflow,
  requests = new Map(),
  refreshPromise = null,
  refreshForce = false
function close() {
  if (!sending.value) emit('update:modelValue', false)
}
useOverlay(() => props.modelValue, panel, close)
function refresh(force = true) {
  if (force) {
    refreshForce = true
    refreshing.value = true
  }
  if (refreshPromise) return refreshPromise
  if (!props.modelValue || disposed || loadingMore.value)
    return Promise.resolve()
  const task = fetchLatest()
  refreshPromise = task
  task.finally(() => {
    if (refreshPromise === task) refreshPromise = null
  })
  return task
}
async function fetchLatest() {
  if (!props.modelValue || disposed) return
  const generation = epoch
  const forced = refreshForce
  refreshing.value = forced
  if (forced && !messages.value.length) loading.value = true
  try {
    await refreshState()
    if (generation !== epoch) return
    const latest = Number(state.value.latest_message_id || 0)
    if (
      !refreshForce &&
      !stateError.value &&
      !error.value &&
      latest === Number(messages.value.at(-1)?.id || 0)
    )
      return
    const { data, headers } = await userApi.getSupportMessages()
    if (generation !== epoch || loadingMore.value) return
    if (!Array.isArray(data)) throw Error('Неверный ответ сервера')
    messages.value = mergeSupportMessages(messages.value, data)
    const first = data[0]?.id
    if (!first || messages.value.length === data.length)
      hasMore.value = headers['x-support-has-more'] === 'true'
    error.value = ''
  } catch (e) {
    if (generation === epoch)
      error.value = e.message || 'Не удалось загрузить переписку.'
  } finally {
    if (generation === epoch) {
      refreshing.value = false
      loading.value = false
      refreshForce = false
    }
  }
}
async function older() {
  if (loadingMore.value || !messages.value.length) return
  loadingMore.value = true
  const generation = epoch
  try {
    const { data, headers } = await userApi.getSupportMessages(
      messages.value[0].id,
    )
    if (generation !== epoch) return
    if (!Array.isArray(data)) throw Error('Неверный ответ сервера')
    messages.value = [
      ...data.filter((m) => !messages.value.some((old) => old.id === m.id)),
      ...messages.value,
    ]
    hasMore.value = headers['x-support-has-more'] === 'true'
    error.value = ''
  } catch (e) {
    if (generation === epoch)
      error.value = 'Не удалось загрузить предыдущие сообщения.'
  } finally {
    if (generation === epoch) loadingMore.value = false
  }
}
async function markRead(id) {
  readThrough = Math.max(readThrough, id)
  if (reading || disposed || !props.modelValue || document.hidden) return
  reading = true
  const generation = epoch,
    snapshot = readThrough
  try {
    await userApi.readSupport(snapshot)
    if (generation === epoch) await refreshState()
  } catch (e) {
    /* Badge stays visible until a confirmed acknowledgement. */
  } finally {
    if (generation === epoch) reading = false
    if (generation === epoch && readThrough > snapshot) markRead(readThrough)
  }
}
async function send() {
  if (
    sending.value ||
    (!text.value.trim() && !files.value.length) ||
    files.value.some((item) => item.preparing)
  )
    return
  sending.value = true
  sendError.value = ''
  const generation = epoch
  try {
    const batch = supportBatch(
      files.value,
      requireSupportText(supportMessageText(text.value, orderReference.value)),
      requests,
    )
    for (const { item, key, request } of batch) {
      if (generation !== epoch || disposed) return
      const transfer = beginUpload(!!item, item?.id)
      try {
        let response
        if (item) {
          const body = new FormData()
          body.append('text', request.text.trim())
          body.append('file', item.file)
          response = await userApi.sendSupportMessage(
            body,
            true,
            request.id,
            transfer.onUploadProgress,
          )
        } else
          response = await userApi.sendSupportMessage(
            { text: request.text.trim() },
            false,
            request.id,
          )
        if (generation !== epoch || disposed) return
        const message = requireSupportCommit(response.data)
        const origin = item ? composer.value?.capture(item.id) : null
        transfer.complete(response.data?.attachment)
        if (
          supportMessageText(text.value, orderReference.value) === request.text
        )
          text.value = ''
        if (item)
          files.value = files.value.filter((entry) => entry.id !== item.id)
        requests.delete(key)
        if (
          message?.id &&
          !messages.value.some((entry) => entry.id === message.id)
        ) {
          messages.value = [...messages.value, message].sort(
            (a, b) => a.id - b.id,
          )
          await nextTick()
          timeline.value?.arrive(message.id, origin)
        } else {
          if (refreshPromise) await refreshPromise
          await refresh()
          await nextTick()
          timeline.value?.arrive(
            message?.id || messages.value.at(-1)?.id,
            origin,
          )
        }
      } catch (error) {
        transfer.fail()
        throw error
      }
    }
    refresh()
  } catch (error) {
    if (generation === epoch)
      sendError.value =
        (error.message || 'Не удалось отправить.') +
        ' Оставшиеся вложения и текст сохранены. Повторите отправку.'
  } finally {
    if (generation === epoch) sending.value = false
  }
}
function visible() {
  if (!document.hidden && props.modelValue) {
    refresh(false)
    if (readThrough) markRead(readThrough)
  }
}
function online() {
  visible()
}
watch(
  () => props.userId,
  () => {
    epoch++
    reading = false
    refreshPromise = null
    requests.clear()
    resetUpload()
    messages.value = []
    text.value = ''
    orderReference.value = ''
    files.value = []
    readThrough = 0
    error.value = ''
    sendError.value = ''
    refreshing.value = false
    loadingMore.value = false
    sending.value = false
    if (props.modelValue) nextTick(refresh)
  },
)
watch(
  () => props.modelValue,
  (open) => {
    clearInterval(timer)
    document.body.classList.toggle('support-conversation-open', open)
    if (open) {
      bodyOverflow = document.body.style.overflow
      document.body.style.overflow = 'hidden'
      refresh()
      timer = setInterval(visible, 4000)
    } else {
      document.body.style.overflow = bodyOverflow || ''
    }
  },
  { immediate: true },
)
function unload(event) {
  if (!text.value && !files.value.length && !sending.value) return
  event.preventDefault()
  event.returnValue = ''
}
function hasPendingDraftRequest() {
  return (
    files.value.some((item) => requests.has(item.id)) ||
    requests.get('text')?.text ===
      supportMessageText(text.value, orderReference.value)
  )
}
function openForOrder(event) {
  // Preserve any frozen partial upload/retry context and the user's draft.
  const orderID = safeSupportOrderID(event.detail?.orderID)
  if (orderID && !hasPendingDraftRequest() && !sending.value)
    orderReference.value = orderID
  emit('update:modelValue', true)
}
window.addEventListener('fusion:open-support', openForOrder)
document.addEventListener('visibilitychange', visible)
window.addEventListener('online', online)
window.addEventListener('beforeunload', unload)
onBeforeUnmount(() => {
  document.body.classList.remove('support-conversation-open')
  disposed = true
  epoch++
  clearInterval(timer)
  document.removeEventListener('visibilitychange', visible)
  window.removeEventListener('online', online)
  window.removeEventListener('beforeunload', unload)
  window.removeEventListener('fusion:open-support', openForOrder)
  if (props.modelValue) document.body.style.overflow = bodyOverflow || ''
})
</script>
<style>
body.modal-open.support-conversation-open {
  touch-action: auto;
}
.support-user-dialog {
  position: fixed;
  inset-inline: 0;
  top: var(--support-top, 0px);
  height: var(--support-height, 100dvh);
  width: min(100%, 640px);
  margin: auto;
  z-index: 240;
  box-shadow:
    0 0 0 100vmax #070b11bf,
    0 24px 90px #0008;
  outline: 0;
  overscroll-behavior: contain;
}
.support-user-dialog .support-chat-header {
  padding-top: calc(8px + var(--tg-content-safe-area-inset-top, 0px));
}
.support-dialog-enter-active {
  transition:
    opacity 0.22s,
    transform 0.28s cubic-bezier(0.2, 0.8, 0.2, 1);
}
.support-dialog-leave-active {
  transition:
    opacity 0.15s,
    transform 0.18s;
}
.support-dialog-enter-from,
.support-dialog-leave-to {
  opacity: 0;
  transform: translateY(16px);
}
@media (min-width: 768px) {
  .support-user-dialog {
    top: calc(var(--support-top, 0px) + 32px);
    height: calc(var(--support-height, 100dvh) - 64px);
    max-height: 900px;
    border: 1px solid #ffffff1a;
    border-radius: 24px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .support-dialog-enter-active,
  .support-dialog-leave-active {
    transition: none;
  }
}
</style>
