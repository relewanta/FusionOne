<template>
  <BaseModal
    v-model="open"
    title="Внутренние заметки"
    panel-class="admin-panel admin-notes-modal"
    reduce-effects
  >
    <template #title-suffix>
      <AdminTooltip label="Как работают внутренние заметки?">
        Заметки видит только команда поддержки. Клиент их не получает. Для
        каждого обращения хранятся последние 50 заметок.
      </AdminTooltip>
    </template>

    <div class="ad-notes-content">
      <section class="ad-notes-history" aria-label="История заметок">
        <div class="ad-notes-heading">
          <h2>История</h2>
          <span v-if="loading && notes.length" class="ad-notes-count"
            >Обновляем…</span
          >
          <span v-else class="ad-notes-count">{{ notes.length }} / 50</span>
        </div>

        <p v-if="loading && !notes.length" class="ad-notes-state" role="status">
          Загружаем заметки…
        </p>
        <div v-else-if="error" class="ad-notes-error" role="alert">
          <span>{{ error }}</span>
          <button type="button" class="ad-link-button" @click="load">
            Повторить
          </button>
        </div>
        <p v-else-if="!notes.length" class="ad-notes-state">
          Заметок пока нет.
        </p>
        <ul v-else class="ad-notes-list">
          <li v-for="note in notes" :key="note.id">
            <div class="ad-note-meta">
              <strong>{{ note.author || "Команда поддержки" }}</strong>
              <time :datetime="note.created_at">
                {{ formatDate(note.created_at) }}
              </time>
            </div>
            <p>{{ note.text }}</p>
          </li>
        </ul>
      </section>

      <form class="ad-notes-form" @submit.prevent="send">
        <label for="internal-note-text">Новая заметка</label>
        <textarea
          id="internal-note-text"
          v-model="text"
          rows="3"
          maxlength="4096"
          placeholder="Напишите заметку для команды поддержки…"
          :disabled="busy"
          required
        />
        <div class="ad-notes-form-footer">
          <span>{{ text.length }} / 4096</span>
          <button
            type="submit"
            class="ad-button ad-primary"
            :disabled="busy || !text.trim()"
          >
            {{ busy ? "Сохраняем…" : "Сохранить заметку" }}
          </button>
        </div>
      </form>
    </div>
  </BaseModal>
</template>

<script setup>
import { ref, watch } from "vue";
import api from "@/api";
import BaseModal from "@/components/ui/BaseModal.vue";
import AdminTooltip from "../shared/AdminTooltip.vue";

const open = defineModel({ type: Boolean, default: false });
const props = defineProps({ ticketId: { type: String, required: true } });

const text = ref("");
const notes = ref([]);
const error = ref("");
const loading = ref(false);
const busy = ref(false);
let requestSequence = 0;

watch(
  () => props.ticketId,
  () => {
    requestSequence++;
    text.value = "";
    notes.value = [];
    error.value = "";
    loading.value = false;
    open.value = false;
  },
);

watch(open, (value) => {
  if (value) load();
});

async function load() {
  const sequence = ++requestSequence;
  const ticketId = props.ticketId;
  loading.value = true;
  error.value = "";
  try {
    const { data } = await api.get("/admin/support/notes", {
      params: { ticket_id: ticketId },
    });
    if (sequence === requestSequence && ticketId === props.ticketId) {
      notes.value = Array.isArray(data) ? data : [];
    }
  } catch (err) {
    if (sequence === requestSequence && ticketId === props.ticketId) {
      error.value = err.message || "Не удалось загрузить заметки.";
    }
  } finally {
    if (sequence === requestSequence) loading.value = false;
  }
}

async function send() {
  const note = text.value.trim();
  if (busy.value || !note) return;

  busy.value = true;
  error.value = "";
  try {
    await api.post("/admin/support/notes", {
      ticket_id: props.ticketId,
      text: note,
    });
    text.value = "";
    await load();
  } catch (err) {
    error.value = err.message || "Не удалось сохранить заметку.";
  } finally {
    busy.value = false;
  }
}

function formatDate(value) {
  const date = new Date(value);
  if (!Number.isFinite(date.getTime())) return "";
  return date.toLocaleString("ru-RU", {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });
}
</script>

<style scoped>
.ad-notes-content {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-height: 0;
}
.ad-notes-history {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-height: 0;
}
.ad-notes-heading,
.ad-note-meta,
.ad-notes-form-footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}
.ad-notes-heading h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}
.ad-notes-count,
.ad-note-meta time,
.ad-notes-form-footer > span {
  color: var(--admin-kit-dim);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
}
.ad-notes-list {
  display: flex;
  flex-direction: column;
  max-height: min(34dvh, 280px);
  overflow: auto;
  padding: 0;
  margin: 0;
  list-style: none;
  overscroll-behavior: contain;
}
.ad-notes-list li {
  padding: 12px 0;
  border-bottom: 1px solid var(--admin-kit-line-soft);
}
.ad-notes-list li:last-child {
  border-bottom: 0;
}
.ad-note-meta strong {
  min-width: 0;
  overflow-wrap: anywhere;
  color: var(--admin-kit-text);
  font-size: 14px;
  font-weight: 600;
}
.ad-note-meta time {
  flex: none;
}
.ad-notes-list li p {
  margin: 5px 0 0;
  color: var(--admin-kit-muted);
  font-size: 14px;
  line-height: 1.5;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.ad-notes-state {
  margin: 0;
  padding: 12px 0;
  color: var(--admin-kit-muted);
  font-size: 14px;
}
.ad-notes-error {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  color: #e3a3aa;
  font-size: 13px;
}
.ad-link-button {
  flex: none;
  color: var(--admin-kit-accent);
  font-size: 13px;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.ad-notes-form {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding-top: 14px;
  border-top: 1px solid var(--admin-kit-line-soft);
}
.ad-notes-form > label {
  color: var(--admin-kit-text);
  font-size: 14px;
  font-weight: 550;
}
.ad-notes-form > textarea {
  display: block;
  width: 100%;
  min-height: 104px;
  padding: 12px 14px;
  resize: vertical;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  background: rgba(13, 14, 17, 0.9);
  color: var(--admin-kit-text);
  font: inherit;
  line-height: 1.5;
}
.ad-notes-form > textarea::placeholder {
  color: var(--admin-kit-dim);
}
.ad-notes-form > textarea:focus-visible {
  outline: 1px solid rgba(174, 177, 214, 0.68);
  outline-offset: 0;
  border-color: rgba(174, 177, 214, 0.68);
}
.ad-notes-form-footer {
  margin-top: 2px;
}
.ad-notes-form-footer .ad-button {
  min-width: 180px;
}
:global(.admin-context [role="dialog"] > .admin-notes-modal) {
  padding: 14px 20px calc(16px + env(safe-area-inset-bottom)) !important;
}
:global(.admin-context [role="dialog"] > .admin-notes-modal > .flex.items-center.justify-between) {
  padding-bottom: 12px;
  margin-bottom: 12px;
}
:global(.admin-context [role="dialog"] > .admin-notes-modal > .min-h-0.overflow-y-auto) {
  gap: 12px;
}
:global(.admin-context [role="dialog"] > .admin-notes-modal .ad-notes-form > textarea:focus-visible) {
  outline: 1px solid rgba(174, 177, 214, 0.68);
  outline-offset: 0;
  box-shadow: none;
}
@media (max-width: 420px) {
  .ad-notes-form-footer {
    align-items: stretch;
    flex-direction: column;
  }
  .ad-notes-form-footer > span {
    align-self: flex-end;
  }
  .ad-notes-form-footer .ad-button {
    width: 100%;
  }
}
</style>
