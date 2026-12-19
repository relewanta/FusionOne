<template>
  <section class="support-chat ad-chat" aria-label="Переписка с клиентом">
    <template v-if="ticket">
      <header class="support-chat-header">
        <button
          type="button"
          class="support-icon-button ad-chat-back"
          aria-label="Назад к обращениям"
          :disabled="batchSending || replyLoading || closeLoading"
          @click="$emit('back')"
        >
          <AdminIcon name="arrow-left" :size="21" />
        </button>
        <span class="support-chat-avatar"
          ><AdminIcon name="user" :size="20"
        /></span>
        <div class="support-chat-heading">
          <strong>{{
            ticket.tg_username
              ? ticket.tg_username.includes('@')
                ? ticket.tg_username
                : '@' + ticket.tg_username
              : 'Клиент ' + String(ticket.user_id).slice(0, 6)
          }}</strong
          ><small
            >#{{ ticket.id.slice(0, 8) }} · {{ ticket.devices || 0 }} устр. ·
            {{ ticket.status === 'open' ? 'Открыто' : 'Закрыто' }}</small
          >
        </div>
        <button
          v-if="ticket.status === 'open'"
          type="button"
          class="support-chat-header-action"
          aria-label="Закрыть обращение"
          :disabled="batchSending || replyLoading || closeLoading"
          @click="$emit('close')"
        >
          <AdminIcon name="check" :size="18" />
          <span class="support-close-label"
            >Закрыть обращение</span
          >
        </button>
        <button
          v-if="ticket.status === 'open'"
          type="button"
          class="support-chat-header-action"
          :aria-label="
            ticket.assigned_admin_id
              ? 'В работе у сотрудника №' + ticket.assigned_admin_id
              : 'Взять в работу'
          "
          :title="
            ticket.assigned_admin_id
              ? 'В работе у сотрудника №' + ticket.assigned_admin_id
              : 'Взять в работу'
          "
          @click="$emit('claim')"
        >
          <AdminIcon name="users" :size="18" />
          <span class="support-close-label">{{
            ticket.assigned_admin_id
              ? 'В работе · №' + ticket.assigned_admin_id
              : 'Взять в работу'
          }}</span>
        </button>
        <button
          type="button"
          class="support-icon-button"
          aria-label="Внутренние заметки"
          @click="notesOpen = true"
        >
          <AdminIcon name="file-text" :size="18" />
        </button>
      </header>
      <InternalNotes v-model="notesOpen" :ticket-id="ticket.id" />
      <SupportTimeline
        ref="timeline"
        :messages="messages"
        own-type="admin"
        :loading="loading"
        :error="error"
        :has-more="hasMore"
        :loading-more="olderLoading"
        :conversation-key="ticket.id"
        :active="active"
        empty-title="Сообщений пока нет"
        empty-text="Здесь будет переписка с клиентом."
        @retry="$emit('retry')"
        @older="$emit('older')"
        @read="$emit('read', ticket.id, $event)"
      />
      <SupportComposer
        :key="ticket.id"
        v-if="ticket.status === 'open'"
        v-model="replyText"
        ref="composer"
        v-model:files="selectedFiles"
        :templates="templates"
        :busy="batchSending || replyLoading"
        :upload="upload"
        :disabled="closeLoading || loading || !!error"
        :error="sendError"
        label="Ответ клиенту"
        placeholder="Введите ответ клиенту..."
        send-label="Отправить ответ"
        @submit="submitReply"
      />
      <div v-else class="support-closed-note">
        Обращение закрыто. Переписка сохранена в архиве.
      </div>
    </template>
    <AdminState
      v-else
      icon="message"
      title="Выберите обращение"
      description="Сначала — обращения, в которых клиент ждёт ответа."
    />
  </section>
</template>
<script setup>
import InternalNotes from './InternalNotes.vue'
const notesOpen = ref(false)
import { ref, watch, nextTick, computed } from 'vue'
import AdminIcon from '../shared/AdminIcon.vue'
import AdminState from '../shared/AdminState.vue'
import SupportTimeline from '@/components/support/SupportTimeline.vue'
import SupportComposer from '@/components/support/SupportComposer.vue'
import { supportBatch } from '@/utils/supportBatch.js'
import { useSupportUpload } from '@/composables/useSupportUpload'
const { upload, begin: beginUpload, reset: resetUpload } = useSupportUpload()
const props = defineProps({
    ticket: Object,
    messages: { type: Array, default: () => [] },
    templates: { type: Array, default: () => [] },
    loading: Boolean,
    replyLoading: Boolean,
    closeLoading: Boolean,
    error: String,
    hasMore: Boolean,
    olderLoading: Boolean,
    active: { type: Boolean, default: true },
    onSendReply: Function,
  }),
  emit = defineEmits([
    'claim',
    'back',
    'close',
    'retry',
    'draft-change',
    'read',
    'older',
  ])
const replyText = ref(''),
  selectedFiles = ref([]),
  batchSending = ref(false),
  composer = ref(null),
  timeline = ref(null),
  sendError = ref(''),
  drafts = new Map(),
  requests = new Map()
function saveDraft(id) {
  if (!id) return
  if (replyText.value || selectedFiles.value.length)
    drafts.set(id, { text: replyText.value, files: selectedFiles.value })
  else drafts.delete(id)
  emit('draft-change', drafts.size > 0, [...drafts.keys()])
}
watch([replyText, selectedFiles], () => saveDraft(props.ticket?.id))
watch(
  () => props.ticket?.id,
  (id, prev) => {
    resetUpload()
    batchSending.value = false
    saveDraft(prev)
    const draft = drafts.get(id)
    replyText.value = draft?.text || ''
    selectedFiles.value = draft?.files || []
    sendError.value = ''
  },
  { flush: 'sync' },
)
async function submitReply() {
  if (
    batchSending.value ||
    props.replyLoading ||
    props.closeLoading ||
    props.loading ||
    props.error ||
    (!replyText.value.trim() && !selectedFiles.value.length) ||
    selectedFiles.value.some((item) => item.preparing)
  )
    return
  const id = props.ticket?.id
  if (!id) return
  batchSending.value = true
  sendError.value = ''
  let pending = requests.get(id)
  if (!pending) {
    pending = new Map()
    requests.set(id, pending)
  }
  const batch = supportBatch(selectedFiles.value, replyText.value, pending)
  try {
    for (const { item, key, request } of batch) {
      if (id !== props.ticket?.id) return
      const transfer = beginUpload(!!item, item?.id)
      let committed = false
      const acknowledge = (summary, message) => {
        if (committed || id !== props.ticket?.id) return
        committed = true
        const origin = item ? composer.value?.capture(item.id) : null
        transfer.complete(summary)
        if (replyText.value === request.text) replyText.value = ''
        if (item)
          selectedFiles.value = selectedFiles.value.filter(
            (entry) => entry.id !== item.id,
          )
        pending.delete(key)
        saveDraft(id)
        nextTick(() =>
          timeline.value?.arrive(
            message?.id || props.messages.at(-1)?.id,
            origin,
          ),
        )
      }
      let sent = false
      try {
        sent = await props.onSendReply?.({
          text: request.text.trim(),
          file: item?.file,
          requestID: request.id,
          onUploadProgress: transfer.onUploadProgress,
          onUploaded: acknowledge,
        })
      } catch {
        /* Keep the remaining draft. */
      }
      if (id !== props.ticket?.id) return
      if (!sent && !committed) {
        transfer.fail()
        sendError.value =
          'Не удалось подтвердить отправку. Оставшиеся вложения и текст сохранены. Повтор не создаст дубль.'
        return
      }
      if (!committed) acknowledge()
    }
  } finally {
    batchSending.value = false
  }
}
defineExpose({
  discardCurrent() {
    replyText.value = ''
    selectedFiles.value = []
    saveDraft(props.ticket?.id)
  },
  currentDirty: computed(
    () => !!replyText.value || !!selectedFiles.value.length,
  ),
})
</script>
<style scoped>
.ad-chat {
  flex: 1;
  border: 1px solid var(--ad-line);
  border-radius: 20px;
  height: 100%;
  min-width: 0;
}
.ad-chat-back {
  display: none;
}
.ad-chat > .ad-state {
  margin: auto;
  border: 0;
  background: transparent;
}
@media (max-width: 767px) {
  .ad-chat {
    border: 0;
    border-radius: 0;
  }
  .ad-chat .ad-chat-back {
    display: grid;
  }
  .ad-chat .support-chat-avatar {
    display: none;
  }
}
</style>
