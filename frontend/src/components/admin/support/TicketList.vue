<template>
  <section class="ad-ticket-list" aria-label="Очередь обращений">
    <div class="ad-between">
      <h2>
        Обращения <span class="ad-badge">{{ total ?? tickets.length }}</span>
      </h2>
      <div class="ad-actions">
        <button
          v-if="canManageTemplates"
          type="button"
          class="ad-icon-button ad-mobile-templates"
          aria-label="Управление шаблонами ответов"
          @click="$emit('manage-templates')"
        >
          <AdminIcon name="file-text" :size="18" /></button
        ><button
          type="button"
          class="ad-icon-button"
          aria-label="Обновить обращения"
          :disabled="loading"
          @click="$emit('retry')"
        >
          <AdminIcon name="refresh" :size="18" />
        </button>
      </div>
    </div>
    <div class="ad-tabs">
      <button
        :aria-pressed="status === 'open'"
        :disabled="busy"
        @click="statusChange('open')"
      >
        Открытые</button
      ><button
        :aria-pressed="status === 'closed'"
        :disabled="busy"
        @click="statusChange('closed')"
      >
        Архив
      </button>
    </div>
    <label class="ad-search"
      ><AdminIcon name="search" :size="17" /><span class="ad-sr-only"
        >Поиск обращений</span
      ><input
        v-model="query"
        type="search"
        placeholder="Имя, ID или текст сообщения"
    /></label>
    <button
      v-if="status === 'open'"
      type="button"
      class="ad-waiting-filter"
      :aria-pressed="waitingOnly"
      @click="waitingOnly = !waitingOnly"
    >
      <span class="ad-waiting-dot" />Ждут ответа
    </button>
    <p v-if="error" class="ad-inline-error" role="alert">{{ error }}</p>
    <div class="ad-ticket-scroll">
      <AdminState
        v-if="loading && !tickets.length"
        loading
        title="Загружаем…"
      />
      <button
        v-for="ticket in filtered"
        :key="ticket.id"
        type="button"
        class="ad-ticket"
        :class="{ 'ad-ticket-unread': ticket.unread_count > 0 }"
        :aria-pressed="selectedId === ticket.id"
        :disabled="busy"
        @click="$emit('select', ticket)"
      >
        <span class="ad-ticket-avatar"
          ><AdminIcon name="user" :size="19" /></span
        ><span class="ad-ticket-body"
          ><span class="ad-ticket-top"
            ><strong>{{
              ticket.tg_username
                ? ticket.tg_username.includes("@")
                  ? ticket.tg_username
                  : "@" + ticket.tg_username
                : "Клиент " + String(ticket.user_id).slice(0, 6)
            }}</strong
            ><time>{{ ticketDate(ticket.updated_at) }}</time></span
          ><span
            class="ad-ticket-preview"
            :class="{ 'ad-ticket-draft': draftIds.includes(ticket.id) }"
            >{{
              draftIds.includes(ticket.id)
                ? "Черновик ответа"
                : (ticket.last_sender_type === "admin" ? "Поддержка: " : "") +
                  (ticket.last_message || "Откройте переписку")
            }}</span
          ><span class="ad-ticket-bottom"
            ><span
              v-if="
                ticket.status === 'open' && ticket.last_sender_type === 'user'
              "
              class="ad-ticket-waiting"
              >Ждёт ответа</span
            ><span v-else>#{{ ticket.id.slice(0, 8) }}</span
            ><span
              v-if="ticket.unread_count > 0"
              class="support-unread-count"
              >{{
                ticket.unread_count > 99 ? "99+" : ticket.unread_count
              }}</span
            ></span
          ></span
        >
      </button>
      <AdminState
        v-if="!loading && !error && !filtered.length"
        :title="
          query
            ? 'Ничего не найдено'
            : waitingOnly
              ? 'Все обращения обработаны'
              : status === 'open'
                ? 'Открытых обращений нет'
                : 'Архив пока пуст'
        "
        :description="
          query
            ? 'Попробуйте другой запрос.'
            : 'Новые сообщения появятся автоматически.'
        "
        icon="message"
      />
    </div>
    <nav
      v-if="total > 100"
      class="ad-queue-pages"
      aria-label="Страницы обращений"
    >
      <button
        type="button"
        class="ad-button ad-secondary"
        :disabled="busy || loading || page <= 1"
        aria-label="Предыдущие обращения"
        @click="$emit('page', page - 1)"
      >
        Назад</button
      ><span>{{ page }} / {{ Math.ceil(total / 100) }}</span
      ><button
        type="button"
        class="ad-button ad-secondary"
        :disabled="busy || loading || page >= Math.ceil(total / 100)"
        aria-label="Следующие обращения"
        @click="$emit('page', page + 1)"
      >
        Дальше
      </button>
    </nav>
  </section>
</template>
<script setup>
import { ref, computed, watch, onBeforeUnmount } from "vue";
import AdminIcon from "../shared/AdminIcon.vue";
import AdminState from "../shared/AdminState.vue";
const props = defineProps({
    tickets: { type: Array, default: () => [] },
    canManageTemplates: Boolean,
    total: Number,
    page: { type: Number, default: 1 },
    queryValue: String,
    waiting: Boolean,
    selectedId: String,
    status: String,
    loading: Boolean,
    error: String,
    busy: Boolean,
    draftIds: { type: Array, default: () => [] },
  }),
  emit = defineEmits([
    "update:status",
    "select",
    "retry",
    "search",
    "page",
    "manage-templates",
  ]);
const query = ref(props.queryValue || ""),
  waitingOnly = ref(props.waiting || false),
  filtered = computed(() => props.tickets);
let searchTimer;
watch(query, (q) => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(
    () => emit("search", { q: q.trim(), waiting: waitingOnly.value }),
    250,
  );
});
watch(waitingOnly, (waiting) => {
  clearTimeout(searchTimer);
  emit("search", { q: query.value.trim(), waiting });
});
function statusChange(status) {
  waitingOnly.value = false;
  emit("update:status", status);
}
onBeforeUnmount(() => clearTimeout(searchTimer));

function ticketDate(d) {
  const date = new Date(d);
  return date.toLocaleDateString("ru-RU") ===
    new Date().toLocaleDateString("ru-RU")
    ? date.toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" })
    : date.toLocaleDateString("ru-RU", { day: "numeric", month: "short" });
}
</script>
<style scoped>
.ad-mobile-templates {
  display: none;
}
.ad-ticket-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 334px;
  flex: none;
  border: 1px solid var(--ad-line);
  border-radius: 20px;
  background: #1a2029;
  padding: 14px;
  min-height: 0;
  height: 100%;
}
.admin-shell #admin-workspace .ad-ticket-list {
  border: 0;
  border-radius: 0;
  background: transparent;
  box-shadow: none;
  padding: 0;
  min-width: 0;
}
.ad-ticket-list h2 {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 17px;
  font-weight: 600;
  margin: 0;
}
.admin-shell #admin-workspace .ad-ticket-list h2 .ad-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  flex: none;
  width: 36px;
  min-width: 36px;
  height: 36px;
  padding: 0;
  border: 1px solid var(--admin-kit-accent);
  border-radius: 50%;
  background: var(--admin-kit-accent);
  color: #17181c;
  font-size: 14px;
  font-variant-numeric: tabular-nums;
}
.ad-ticket-list > .ad-search {
  flex: none;
  min-width: 0;
  min-height: 40px;
}
.ad-ticket-list > .ad-tabs {
  align-self: stretch;
}
.ad-ticket-list > .ad-tabs button {
  flex: 1;
  min-height: 37px;
  padding: 7px;
}
.ad-waiting-filter {
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 7px 10px;
  border: 1px solid transparent;
  border-radius: 10px;
  color: var(--ad-muted);
  font-size: 12px;
  text-align: left;
  min-height: 34px;
}
.ad-waiting-filter[aria-pressed="true"] {
  background: #c7dff50b;
  border-color: #b9daf52b;
  color: #d5e8f8;
}
.ad-waiting-filter > span:nth-child(2) {
  margin-left: auto;
  font-variant-numeric: tabular-nums;
}
.ad-waiting-dot {
  width: 5px;
  height: 5px;
  background: #e5c58f;
  border-radius: 50%;
}
.ad-ticket-scroll {
  display: flex;
  flex-direction: column;
  gap: 3px;
  overflow: auto;
  min-height: 0;
  flex: 1;
  padding-bottom: 4px;
  scrollbar-width: thin;
}
.ad-ticket {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 10px;
  border: 1px solid transparent;
  border-radius: 13px;
  background: transparent;
  text-align: left;
  flex: none;
  min-width: 0;
  width: 100%;
  transition:
    background-color 0.16s,
    border-color 0.16s;
}
.ad-ticket[aria-pressed="true"] {
  background: #b9daf50b;
  border-color: #b9daf538;
}
.ad-ticket:hover {
  background: #ffffff03;
  border-color: #b9daf51b;
}
.ad-ticket-unread {
  background: #c8e1fa05;
}
.ad-ticket:disabled {
  opacity: 0.6;
}
.ad-ticket-avatar {
  display: grid;
  place-items: center;
  flex: none;
  width: 33px;
  height: 33px;
  border-radius: 11px;
  color: #a6bed2;
  background: #ffffff06;
  border: 1px solid #ffffff08;
}
.ad-ticket-body {
  display: flex;
  flex-direction: column;
  min-width: 0;
  flex: 1;
  gap: 5px;
}
.ad-ticket-top {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
}
.ad-ticket strong {
  font-size: 14px;
  font-weight: 550;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  flex: 1;
}
.ad-ticket-top time {
  font-size: 10px;
  color: var(--ad-muted);
  flex: none;
}
.ad-ticket-preview {
  font-size: 12px;
  line-height: 1.5;
  color: var(--ad-muted);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}
.ad-ticket-unread .ad-ticket-preview {
  color: #c8d7e5;
}
.ad-ticket-draft {
  color: #e1c58d !important;
}
.ad-ticket-bottom {
  display: flex;
  align-items: center;
  justify-content: space-between;
  font-size: 10px;
  color: var(--ad-muted);
  min-height: 20px;
}
.ad-ticket-waiting {
  color: #e2c18e;
}
.ad-ticket-scroll > .ad-state {
  padding: 25px 12px;
  min-height: 160px;
}
.ad-ticket-list > .ad-inline-error {
  font-size: 12px;
}
.ad-queue-pages {
  display: flex;
  align-items: center;
  justify-content: space-between;
  color: var(--ad-muted);
  font-size: 12px;
  flex: none;
}
.ad-queue-limit {
  font-size: 11px !important;
  color: var(--ad-muted);
  margin: 0;
}
@media (max-width: 1100px) {
  .admin-shell #admin-workspace .ad-ticket-list {
    width: 285px;
  }
}
@media (max-width: 767px) {
  .ad-mobile-templates {
    display: inline-grid;
  }
  .admin-shell #admin-workspace .ad-ticket-list {
    width: 100%;
    flex: 1 1 auto;
    min-height: 0;
    gap: 8px;
  }
  .ad-ticket {
    padding: 11px 8px;
  }
  .ad-ticket strong {
    font-size: 15px;
  }
  .ad-ticket-preview {
    font-size: 13px;
  }
  .ad-ticket-top time {
    font-size: 11px;
  }
  .ad-ticket-avatar {
    width: 36px;
    height: 36px;
  }
  .ad-ticket-bottom {
    font-size: 11px;
  }
}
</style>
