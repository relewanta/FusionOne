<template>
  <AdminPage
    title="Клиенты"
    eyebrow="РАБОЧЕЕ ПРОСТРАНСТВО"
    description="Найдите клиента, проверьте подписку и посмотрите историю операций."
    ><template #actions
      ><button
        class="ad-button ad-secondary"
        :disabled="loading"
        @click="fetchUsers"
      >
        <AdminIcon name="refresh" :size="17" />Обновить список
      </button></template
    >
    <div class="ad-toolbar">
      <div class="ad-tabs" aria-label="Статус подписки">
        <button
          v-for="f in filterTabs"
          :key="f.id"
          :aria-pressed="activeFilter === f.id"
          @click="activeFilter = f.id"
        >
          {{ f.label }}
        </button>
      </div>
      <label class="ad-search"
        ><AdminIcon name="search" :size="18" /><span class="ad-sr-only"
          >Поиск клиентов</span
        ><input
          v-model="searchQuery"
          maxlength="256"
          type="search"
          placeholder="Имя, email, Telegram ID или UUID"
          @input="debouncedSearch"
      /></label>
    </div>
    <AdminState
      v-if="loadError"
      error
      title="Список клиентов недоступен"
      :description="loadError"
      retry
      @retry="fetchUsers"
    />
    <AdminState
      v-else-if="loading && !loaded"
      loading
      title="Загружаем клиентов…"
    />
    <template v-if="loaded"
      ><div class="ad-between ad-caption">
        <span>Найдено: {{ totalUsers.toLocaleString("ru-RU") }}</span
        ><span v-if="loading" role="status">Обновляем…</span
        ><span v-else
          >Показано {{ users.length }} · страница {{ currentPage }}</span
        >
      </div>
      <div
        v-if="users.length"
        class="ad-table-wrap ad-user-table"
        role="region"
        aria-label="Таблица клиентов. На узком экране её можно прокручивать по горизонтали."
        tabindex="0"
        :aria-busy="loading"
      >
        <table class="ad-table">
          <thead>
            <tr>
              <th scope="col">Клиент</th>
              <th scope="col">Подписка</th>
              <th scope="col">Устройства</th>
              <th scope="col"><span class="ad-sr-only">Действия</span></th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="user in users"
              :key="user.id"
              class="ad-row-link"
              @click="openUser(user)"
            >
              <td>
                <div class="ad-client-cell">
                  <span class="ad-avatar">{{
                    (user.username || user.email || "#").charAt(0).toUpperCase()
                  }}</span>
                  <div>
                    <strong>{{
                      user.username
                        ? "@" + user.username
                        : user.email || "Клиент без имени"
                    }}</strong
                    ><small v-if="user.username && user.email">{{
                      user.email
                    }}</small
                    ><small class="ad-user-id">{{
                      user.telegram_id
                        ? "TG " + user.telegram_id
                        : "ID " + user.id.slice(0, 8)
                    }}</small>
                  </div>
                </div>
              </td>
              <td>
                <span
                  class="ad-badge"
                  :class="isActive(user) ? 'positive' : ''"
                  >{{
                    isActive(user)
                      ? "Активна"
                      : user.is_active === false
                        ? "Отключена"
                        : "Неактивна"
                  }}</span
                ><small>{{ expiry(user.expire_at) }}</small>
              </td>
              <td>
                <strong>{{ user.devices || 3 }}</strong
                ><small>доступно</small>
              </td>
              <td>
                <button
                  class="ad-button ad-secondary"
                  :aria-label="
                    'Открыть клиента ' +
                    (user.username || user.email || user.id)
                  "
                  @click.stop="openUser(user)"
                >
                  Открыть
                </button>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <AdminState
        v-else-if="!loading && !loadError"
        title="Клиенты не найдены"
        description="Попробуйте другой запрос или измените статус подписки."
      />
      <footer v-if="totalUsers" class="ad-pagination">
        <span>Страница {{ currentPage }} из {{ totalPages }}</span>
        <div class="ad-actions">
          <label class="ad-caption"
            >На странице
            <select
              v-model.number="pageLimit"
              @change="
                currentPage = 1;
                fetchUsers();
              "
              class="ad-page-size"
            >
              <option :value="20">20</option>
              <option :value="50">50</option>
              <option :value="100">100</option>
            </select></label
          ><button
            class="ad-button ad-secondary"
            aria-label="Предыдущая страница"
            :disabled="loading || currentPage <= 1"
            @click="changePage(currentPage - 1)"
          >
            Назад</button
          ><button
            class="ad-button ad-secondary"
            aria-label="Следующая страница"
            :disabled="loading || currentPage >= totalPages"
            @click="changePage(currentPage + 1)"
          >
            Дальше
          </button>
        </div>
      </footer>
    </template>
    <AdminUserDrawer
      v-model="drawerOpen"
      :user="selectedUser"
      :is-admin="isAdmin"
      :history="userHistory"
      :history-loading="historyLoading"
      :history-error="historyError"
      @retry-history="fetchHistory"
      @open-action="openActionModal"
      @open-maintenance="openUserMaintenance"
    />
    <AdminUserActionModal
      v-if="isAdmin"
      v-model="actionModal.open"
      :action-type="actionModal.type"
      :initial-value="actionModal.val"
      :initial-reason="actionModal.reason"
      :loading="actionModal.loading"
      :error="actionModal.error"
      :user="selectedUser"
      @submit="executeAction"
      @refresh="refreshSelected"
    />
  </AdminPage>
</template>
<script setup>
import { onMounted, watch } from "vue";
import { useRouter } from "vue-router";
import { useAuth } from "@/composables/useAuth";
import { useUsers } from "@/composables/useUsers";
import AdminPage from "./shared/AdminPage.vue";
import AdminState from "./shared/AdminState.vue";
import AdminIcon from "./shared/AdminIcon.vue";
import AdminUserDrawer from "./users/AdminUserDrawer.vue";
import AdminUserActionModal from "./users/AdminUserActionModal.vue";
const props = defineProps({
    selectedUserFromGlobal: { type: Object, default: null },
  }),
  emit = defineEmits(["clearGlobalUser"]);
const { isAdmin } = useAuth();
const router = useRouter();
const {
  users,
  searchQuery,
  loading,
  loadError,
  loaded,
  activeFilter,
  currentPage,
  pageLimit,
  totalUsers,
  totalPages,
  filterTabs,
  drawerOpen,
  selectedUser,
  userHistory,
  historyLoading,
  historyError,
  actionModal,
  isExpired,
  fetchUsers,
  fetchHistory,
  refreshSelected,
  changePage,
  debouncedSearch,
  openUser,
  openActionModal,
  executeAction,
} = useUsers();
function openUserMaintenance() {
  if (!selectedUser.value?.id) return;
  router.push({ query: { tab: "settings", section: "maintenance", ops: "issues", user_id: selectedUser.value.id } });
}
const isActive = (u) => u.is_active !== false && !isExpired(u.expire_at);
const expiry = (date) =>
  !date || !Number.isFinite(Date.parse(date)) || Date.parse(date) <= 0
    ? "Без подписки"
    : (isExpired(date) ? "Истекла " : "До ") +
      new Date(date).toLocaleDateString("ru-RU");
watch(
  () => props.selectedUserFromGlobal,
  (user) => {
    if (user) {
      openUser(user);
      emit("clearGlobalUser");
    }
  },
  { immediate: true },
);
onMounted(fetchUsers);
</script>
<style scoped>
.ad-client-cell {
  display: flex;
  align-items: center;
  gap: 13px;
}
.ad-client-cell > div {
  min-width: 0;
  overflow-wrap: anywhere;
}
.ad-user-id {
  font-variant-numeric: tabular-nums;
}
.ad-page-size {
  width: 76px;
  min-height: 44px;
  margin-left: 8px;
  padding: 7px 30px 7px 10px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  background-color: var(--admin-kit-field);
  color: var(--admin-kit-text);
  color-scheme: dark;
}
.admin-shell #admin-workspace .ad-pagination .ad-page-size {
  padding-right: 30px !important;
  background-image: linear-gradient(145deg, rgba(14,15,18,.92), rgba(24,25,29,.88));
  background-position: center;
  background-repeat: no-repeat;
  border-color: var(--admin-kit-line);
}
.admin-shell #admin-workspace .ad-pagination select.ad-page-size {
  background-image:
    url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' width='16' height='16' viewBox='0 0 16 16' fill='none'%3E%3Cpath d='m4 6 4 4 4-4' stroke='%23a0a1a8' stroke-width='1.6' stroke-linecap='round' stroke-linejoin='round'/%3E%3C/svg%3E"),
    linear-gradient(145deg, rgba(14,15,18,.92), rgba(24,25,29,.88));
  background-position: right 9px center, center;
  background-repeat: no-repeat;
}
.admin-shell #admin-workspace .ad-pagination .ad-page-size option {
  background: #17181c;
  color: var(--admin-kit-text);
}
@media (max-width: 767px) {
  .ad-pagination {
    display: grid;
    gap: 10px;
  }
  .ad-pagination > .ad-actions {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) minmax(0, 1fr);
    align-items: center;
    width: 100%;
    gap: 8px;
  }
  .ad-pagination .ad-caption {
    display: flex;
    align-items: center;
    gap: 7px;
    white-space: nowrap;
  }
  .ad-pagination .ad-page-size {
    width: 76px;
    margin: 0;
  }
  .ad-pagination .ad-button {
    width: 100%;
    min-width: 0;
    padding-inline: 8px;
    white-space: nowrap;
  }
}
@media (max-width: 360px) {
  .ad-pagination > .ad-actions {
    grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
  }
  .ad-pagination .ad-caption {
    grid-column: 1 / -1;
    justify-content: space-between;
  }
}
@media (max-width: 767px) {
  .ad-user-table {
    overflow-x: auto;
    overscroll-behavior-x: contain;
    -webkit-overflow-scrolling: touch;
    scrollbar-width: thin;
  }
  .ad-user-table .ad-table {
    min-width: 590px;
  }
}
</style>
