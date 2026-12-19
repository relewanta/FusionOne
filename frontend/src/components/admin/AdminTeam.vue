<template>
  <AdminPage
    title="Команда и доступ"
    eyebrow="УПРАВЛЕНИЕ"
    description="Сотрудники, которым разрешён вход в админку. Права проверяются сервером при каждом запросе."
    ><template #actions
      ><button class="ad-button ad-primary" @click="open">
        <AdminIcon name="plus" :size="17" />Добавить сотрудника
      </button></template
    >
    <div class="ad-between">
      <h2 class="ad-section-title">
        Сотрудники <span class="ad-badge">{{ team.length }}</span>
      </h2>
      <button
        class="ad-icon-button"
        aria-label="Обновить список сотрудников"
        :disabled="loading"
        @click="load"
      >
        <AdminIcon name="refresh" :size="18" />
      </button>
    </div>
    <AdminState
      v-if="error"
      error
      title="Список сотрудников недоступен"
      :description="error"
      retry
      @retry="load"
    /><AdminState
      v-else-if="loading && !loaded"
      loading
      title="Загружаем команду…"
    />
    <div v-if="loaded && team.length" class="ad-table-wrap">
      <table class="ad-table ad-team-table">
        <thead>
          <tr>
            <th scope="col">Сотрудник</th>
            <th scope="col">Доступ</th>
            <th scope="col">Telegram ID</th>
            <th scope="col"><span class="ad-sr-only">Действия</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="member in team" :key="member.id">
            <td>
              <strong>{{ member.name || member.login }}</strong>
              <span v-if="member.id === adminID" class="ad-badge">Это вы</span
              ><small>{{ member.login }}</small>
            </td>
            <td>
              <span
                class="ad-badge"
                :class="member.role === 'admin' ? 'positive' : ''"
                >{{
                  member.role === "admin" ? "Администратор" : "Оператор"
                }}</span
              >
            </td>
            <td>{{ member.telegram_id || "Не привязан" }}</td>
            <td>
              <button
                class="ad-icon-button"
                :disabled="member.id === adminID"
                :aria-label="'Удалить сотрудника ' + member.login"
                :title="
                  member.id === adminID
                    ? 'Собственную учётную запись удалить нельзя'
                    : 'Отозвать доступ'
                "
                @click="
                  target = member;
                  deleteError = '';
                "
              >
                <AdminIcon name="trash" :size="18" />
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <BaseModal
      :model-value="modalOpen"
      :busy="saving"
      title="Новый сотрудник"
      max-width="md"
      panel-class="admin-panel"
      @update:model-value="close"
      ><form @submit.prevent="save" class="ad-stack">
        <fieldset class="ad-stack" :disabled="saving">
          <label class="ad-label"
            ><span>Имя сотрудника</span
            ><input
              v-model="form.name"
              required
              maxlength="100"
              autocomplete="off" /></label
          ><label class="ad-label"
            ><span>Логин</span
            ><input
              v-model="form.login"
              required
              minlength="3"
              maxlength="64"
              pattern="[A-Za-z0-9_.-]+"
              autocomplete="off"
            /><small
              >От 3 до 64 латинских букв, цифр, точек, дефисов или
              подчёркиваний.</small
            ></label
          ><label class="ad-label"
            ><span>Временный пароль</span
            ><input
              v-model="form.password"
              :type="showPassword ? 'text' : 'password'"
              required
              minlength="12"
              maxlength="72"
              autocomplete="new-password"
            /><small
              >Не менее 12 символов и не более 72 байт. Передайте сотруднику по
              защищённому каналу.</small
            ></label
          ><label class="ad-caption"
            ><input type="checkbox" v-model="showPassword" /> Показать
            пароль</label
          >
          <fieldset class="ad-stack">
            <legend class="ad-caption">Права доступа</legend>
            <label v-for="r in roles" :key="r.value" class="ad-switch"
              ><input
                type="radio"
                name="team-role"
                v-model="form.role"
                :value="r.value"
              /><span
                ><strong>{{ r.label }}</strong
                ><small>{{ r.hint }}</small></span
              ></label
            >
          </fieldset>
          <label v-if="form.role === 'admin'" class="ad-switch"
            ><input type="checkbox" v-model="adminConfirmed" required /><span
              ><strong>Подтверждаю полный доступ</strong
              ><small
                >Сотрудник сможет менять цены, подписки, настройки и состав
                команды.</small
              ></span
            ></label
          ><label class="ad-label"
            ><span>Telegram ID · необязательно</span
            ><input
              v-model="form.telegram_id"
              inputmode="numeric"
              pattern="[0-9]*"
              maxlength="16"
          /></label>
        </fieldset>
        <p v-if="saveError" class="ad-inline-error" role="alert">
          {{ saveError }}
        </p>
        <div class="ad-actions ad-end">
          <button
            type="button"
            class="ad-button ad-secondary"
            :disabled="saving"
            @click="close(false)"
          >
            Отмена</button
          ><button class="ad-button ad-primary" :disabled="saving">
            {{ saving ? "Создаём…" : "Создать сотрудника" }}
          </button>
        </div>
      </form></BaseModal
    >
    <AdminConfirm
      :model-value="!!target"
      title="Отозвать доступ сотрудника?"
      :description="
        'Учётная запись «' +
        (target?.name || target?.login) +
        '» будет удалена. Её сеансы потеряют доступ при следующем запросе.'
      "
      :busy="deleting"
      :error="deleteError"
      confirm-label="Отозвать доступ"
      @update:model-value="
        (value) => {
          if (!value) target = null;
        }
      "
      @confirm="remove"
    />
    <AdminConfirm
      v-model="discardOpen"
      title="Закрыть без сохранения?"
      description="Введённые данные сотрудника будут потеряны."
      confirm-label="Закрыть без сохранения"
      @confirm="
        modalOpen = false;
        discardOpen = false;
      "
    />
    <AdminConfirm
      v-model="leaveOpen"
      title="Несохранённые изменения"
      description="Данные нового сотрудника ещё не сохранены."
      confirm-label="Уйти без сохранения"
      :busy="saving || deleting"
      @confirm="leave"
    />
  </AdminPage>
</template>
<script setup>
import { ref, computed, onMounted } from "vue";
import { adminSettingsApi } from "@/api";
import { useAuth } from "@/composables/useAuth";
import { useToast } from "@/composables/useToast";
import { useAdminDraft } from "@/composables/useAdminDraft";
import BaseModal from "@/components/ui/BaseModal.vue";
import AdminPage from "./shared/AdminPage.vue";
import AdminState from "./shared/AdminState.vue";
import AdminIcon from "./shared/AdminIcon.vue";
import AdminConfirm from "./shared/AdminConfirm.vue";
const { adminID } = useAuth(),
  { showToast } = useToast(),
  team = ref([]),
  loading = ref(false),
  loaded = ref(false),
  error = ref(""),
  modalOpen = ref(false),
  saving = ref(false),
  saveError = ref(""),
  target = ref(null),
  deleting = ref(false),
  deleteError = ref(""),
  discardOpen = ref(false),
  showPassword = ref(false),
  adminConfirmed = ref(false),
  form = ref({}),
  baseline = ref("");
const roles = [
  {
    value: "moderator",
    label: "Оператор поддержки",
    hint: "Клиенты и обращения, без управления продажами.",
  },
  {
    value: "admin",
    label: "Администратор",
    hint: "Полный доступ ко всем разделам и операциям.",
  },
];
const dirty = computed(
  () => modalOpen.value && JSON.stringify(form.value) !== baseline.value,
);
const { leaveOpen, leave } = useAdminDraft(
  dirty,
  () => saving.value || deleting.value,
);
async function load() {
  if (loading.value) return;
  loading.value = true;
  error.value = "";
  try {
    const { data } = await adminSettingsApi.getTeam();
    if (!Array.isArray(data))
      throw Error("Сервер вернул неверный список сотрудников.");
    team.value = data;
    loaded.value = true;
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}
function open() {
  form.value = {
    name: "",
    login: "",
    password: "",
    role: "moderator",
    telegram_id: "",
  };
  baseline.value = JSON.stringify(form.value);
  adminConfirmed.value = false;
  showPassword.value = false;
  saveError.value = "";
  modalOpen.value = true;
}
function close(value) {
  if (value || saving.value) return;
  if (dirty.value) discardOpen.value = true;
  else modalOpen.value = false;
}
async function save() {
  if (saving.value) return;
  saveError.value = "";
  const f = form.value,
    bytes = new TextEncoder().encode(f.password).length,
    id = f.telegram_id ? Number(f.telegram_id) : 0;
  if (
    !f.name.trim() ||
    !/^[-a-zA-Z0-9_.]{3,64}$/.test(f.login.trim()) ||
    f.password.length < 12 ||
    bytes > 72 ||
    !Number.isSafeInteger(id) ||
    id < 0 ||
    (f.role === "admin" && !adminConfirmed.value)
  ) {
    saveError.value =
      "Проверьте имя, логин, пароль и подтверждение прав доступа.";
    return;
  }
  saving.value = true;
  try {
    await adminSettingsApi.createTeamMember({
      ...f,
      name: f.name.trim(),
      login: f.login.trim(),
      telegram_id: id,
    });
    form.value.password = "";
    modalOpen.value = false;
    showToast("Сотрудник создан");
    await load();
  } catch (e) {
    saveError.value = e.message;
  } finally {
    saving.value = false;
  }
}
async function remove() {
  if (deleting.value || !target.value) return;
  deleting.value = true;
  deleteError.value = "";
  try {
    await adminSettingsApi.deleteTeamMember(target.value.id,target.value.revision);
    team.value = team.value.filter((m) => m.id !== target.value.id);
    target.value = null;
    showToast("Доступ отозван");
  } catch (e) {
    deleteError.value = e.message;
  } finally {
    deleting.value = false;
  }
}
onMounted(load);
</script>
<style scoped>
.ad-section-title {
  font-size: 17px;
  display: flex;
  align-items: center;
  gap: 10px;
  margin: 0;
}
@media (max-width: 767px) {
  .ad-team-table thead {
    display: none;
  }
  .ad-team-table,
  .ad-team-table tbody {
    display: block;
  }
  .ad-team-table tr {
    display: grid;
    grid-template-columns: 1fr auto;
    gap: 14px;
    padding: 19px;
    border-top: 1px solid var(--ad-line);
  }
  .ad-team-table tr:first-child {
    border: 0;
  }
  .ad-team-table td {
    padding: 0;
    border: 0;
  }
  .ad-team-table td:first-child {
    grid-column: 1/-1;
  }
  .ad-team-table td:nth-child(3) {
    font-size: 12px;
    color: var(--ad-muted);
  }
  .ad-team-table td:last-child {
    grid-column: 2;
    grid-row: 2/4;
    align-self: center;
  }
}
</style>
