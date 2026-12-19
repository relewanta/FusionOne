<template>
  <AdminPage
    title="Автоматизация"
    eyebrow="ПРОДАЖИ И РОСТ"
    description="Возвращайте клиентов с помощью понятных автоматических правил."
    ><template #actions
      ><button type="button" class="ad-button ad-primary" @click="edit()">
        <AdminIcon name="plus" :size="17" />Новое правило
      </button></template
    >
    <div class="ad-card ad-automation-intro">
      <AdminIcon name="robot" :size="26" />
      <div>
        <h2>Как работают правила</h2>
        <p>
          Когда подписка не действует заданное число дней, клиенту начисляется
          бонус. Для каждого правила бонус выдаётся клиенту один раз. Новые
          правила сохраняются выключенными.
        </p>
      </div>
    </div>
    <div class="ad-toolbar">
      <div class="ad-tabs" aria-label="Статус правил">
        <button
          v-for="s in statuses"
          :key="s.id"
          :aria-pressed="filter === s.id"
          @click="filter = s.id"
        >
          {{ s.label }}
        </button>
      </div>
      <button
        class="ad-icon-button"
        aria-label="Обновить правила"
        :disabled="loading"
        @click="load"
      >
        <AdminIcon name="refresh" :size="18" />
      </button>
    </div>
    <AdminState
      v-if="loadError"
      error
      title="Правила недоступны"
      :description="loadError"
      retry
      @retry="load"
    /><AdminState
      v-else-if="loading && !loaded"
      loading
      title="Загружаем правила…"
    />
    <div v-if="loaded && filtered.length" class="ad-rule-grid">
      <article
        v-for="rule in filtered"
        :key="rule.id"
        class="ad-card ad-stack"
        :aria-label="rule.name"
      >
        <div class="ad-between">
          <span class="ad-badge" :class="rule.is_active ? 'positive' : ''">{{
            rule.is_active ? "Работает" : "Выключено"
          }}</span>
          <div class="ad-actions">
            <button
              class="ad-icon-button"
              :aria-label="'Редактировать правило ' + rule.name"
              @click="edit(rule)"
            >
              <AdminIcon name="edit" :size="18" /></button
            ><button
              class="ad-icon-button"
              :aria-label="'Удалить правило ' + rule.name"
              @click="
                target = rule;
                deleteError = '';
              "
            >
              <AdminIcon name="trash" :size="18" />
            </button>
          </div>
        </div>
        <h2>{{ rule.name }}</h2>
        <div class="ad-rule-flow">
          <span
            >Подписка не действует<br /><strong
              >{{ rule.condition_value }} дней</strong
            ></span
          ><AdminIcon name="arrow-right" :size="19" /><span
            >Начислить<br /><strong>+{{ rule.action_value }} дней</strong></span
          >
        </div>
        <div class="ad-rule-message">
          <span class="ad-caption">Лимиты выдачи</span>
          <p>{{ rule.daily_limit_days }} дней в сутки · {{ rule.account_limit_days }} дней на клиента</p>
          <span class="ad-caption">Уведомление клиенту</span>
          <p>{{ rule.notification_text || "Без уведомления" }}</p>
        </div>
      </article>
    </div>
    <AdminState
      v-else-if="loaded && !loadError && !loading"
      icon="robot"
      :title="rules.length ? 'Подходящих правил нет' : 'Правил пока нет'"
      description="Создайте правило и проверьте его условия перед включением."
    />
    <BaseModal
      :model-value="modalOpen"
      :busy="saving"
      :title="form.id ? 'Редактировать правило' : 'Новое правило'"
      max-width="md"
      panel-class="admin-panel"
      @update:model-value="close"
      ><form class="ad-stack" @submit.prevent="save">
        <fieldset class="ad-stack" :disabled="saving">
          <label class="ad-label"
            ><span>Название правила</span
            ><input
              v-model="form.name"
              maxlength="100"
              required
              placeholder="Например, вернуть клиента через месяц" /></label
          ><label class="ad-label"
            ><span>Подписка не действует, дней</span
            ><input
              v-model="form.condition_value"
              type="number"
              min="1"
              max="3650"
              step="1"
              required
            /><small>Срок считается после окончания подписки.</small></label
          ><label class="ad-label"
            ><span>Начислить бонусных дней</span
            ><input
              v-model="form.action_value"
              type="number"
              min="1"
              max="3650"
              step="1"
              required /></label
          ><label class="ad-label"
            ><span>Дневной лимит бонусных дней</span
            ><input v-model="form.daily_limit_days" type="number" min="0" max="365000" step="1" required /><small>Ноль запрещает выдачу при включённом правиле.</small></label
          ><label class="ad-label"
            ><span>Лимит бонусных дней на клиента</span
            ><input v-model="form.account_limit_days" type="number" min="0" max="3650" step="1" required /></label
          ><label class="ad-label"
            ><span>Уведомление клиенту · необязательно</span
            ><textarea
              v-model="form.notification_text"
              maxlength="4096"
              rows="3"
            /><small
              >Сообщение отправляется после успешного начисления.</small
            ></label
          ><label class="ad-switch"
            ><input type="checkbox" v-model="form.is_active" /><span
              ><strong>Правило включено</strong
              ><small
                >После сохранения оно будет применяться к подходящим
                клиентам.</small
              ></span
            ></label
          >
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
            {{ saving ? "Сохраняем…" : "Сохранить правило" }}
          </button>
        </div>
      </form></BaseModal
    >
    <AdminConfirm
      :model-value="!!target"
      title="Удалить правило?"
      :description="
        '«' +
        target?.name +
        '» будет выключено. Уже начисленные бонусы и история сохранятся.'
      "
      :busy="deleting"
      :error="deleteError"
      @update:model-value="
        (v) => {
          if (!v) target = null;
        }
      "
      @confirm="remove"
    />
    <AdminConfirm
      v-model="discard"
      title="Закрыть без сохранения?"
      description="Изменения правила будут потеряны."
      confirm-label="Закрыть без сохранения"
      @confirm="
        modalOpen = false;
        discard = false;
      "
    />
    <AdminConfirm
      v-model="leaveOpen"
      title="Несохранённые изменения"
      description="У правила остался несохранённый черновик."
      confirm-label="Уйти без сохранения"
      :busy="saving || deleting"
      @confirm="leave"
    />
  </AdminPage>
</template>
<script setup>
import { ref, computed, onMounted } from "vue";
import { adminAutomationsApi } from "@/api";
import { useToast } from "@/composables/useToast";
import { useAdminDraft } from "@/composables/useAdminDraft";
import BaseModal from "@/components/ui/BaseModal.vue";
import AdminPage from "./shared/AdminPage.vue";
import AdminState from "./shared/AdminState.vue";
import AdminIcon from "./shared/AdminIcon.vue";
import AdminConfirm from "./shared/AdminConfirm.vue";
const { showToast } = useToast(),
  rules = ref([]),
  loading = ref(false),
  loaded = ref(false),
  loadError = ref(""),
  filter = ref("all"),
  modalOpen = ref(false),
  saving = ref(false),
  saveError = ref(""),
  form = ref({}),
  baseline = ref(""),
  target = ref(null),
  deleting = ref(false),
  deleteError = ref(""),
  discard = ref(false);
const statuses = [
  { id: "all", label: "Все" },
  { id: "active", label: "Работают" },
  { id: "inactive", label: "Выключены" },
];
const filtered = computed(() =>
  rules.value.filter(
    (r) =>
      filter.value === "all" || r.is_active === (filter.value === "active"),
  ),
);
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
  loadError.value = "";
  try {
    const { data } = await adminAutomationsApi.getRules();
    if (!Array.isArray(data))
      throw Error("Сервер вернул неверный список правил.");
    rules.value = data;
    loaded.value = true;
  } catch (e) {
    loadError.value = e.message;
  } finally {
    loading.value = false;
  }
}
function edit(rule) {
  form.value = rule
    ? { ...rule }
    : {
        name: "",
        condition_type: "inactivity_days",
        condition_value: 30,
        action_type: "add_days",
        action_value: 3,
        daily_limit_days: 0,
        account_limit_days: 0,
        notification_text: "",
        is_active: false,
      };
  baseline.value = JSON.stringify(form.value);
  saveError.value = "";
  modalOpen.value = true;
}
function close(value) {
  if (value || saving.value) return;
  if (dirty.value) discard.value = true;
  else modalOpen.value = false;
}
async function save() {
  if (saving.value) return;
  saveError.value = "";
  const data = {
    ...form.value,
    name: form.value.name.trim(),
    condition_value: Number(form.value.condition_value),
    action_value: Number(form.value.action_value),
    daily_limit_days: Number(form.value.daily_limit_days),
    account_limit_days: Number(form.value.account_limit_days),
    expected_revision: form.value.revision || "",
  };
  if (
    !data.name ||
    !Number.isInteger(data.condition_value) ||
    data.condition_value < 1 ||
    data.condition_value > 3650 ||
    !Number.isInteger(data.action_value) ||
    data.action_value < 1 || data.action_value > 3650 ||
    !Number.isInteger(data.daily_limit_days) || data.daily_limit_days < 0 || data.daily_limit_days > 365000 ||
    !Number.isInteger(data.account_limit_days) || data.account_limit_days < 0 || data.account_limit_days > 3650 ||
    (data.is_active && (data.daily_limit_days < data.action_value || data.account_limit_days < data.action_value))
  ) {
    saveError.value = "Проверьте название и целые значения сроков.";
    return;
  }
  saving.value = true;
  try {
    const response = data.id
      ? await adminAutomationsApi.updateRule(data.id, data)
      : await adminAutomationsApi.createRule(data);
    if (!response.data?.id)
      throw Error(
        "Сервер не подтвердил сохранение. Обновите список перед повтором.",
      );
    const index = rules.value.findIndex((r) => r.id === response.data.id);
    if (index < 0) rules.value.push(response.data);
    else rules.value[index] = response.data;
    modalOpen.value = false;
    showToast("Правило сохранено");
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
    await adminAutomationsApi.deleteRule(
      target.value.id,
      target.value.revision,
    );
    const i = rules.value.findIndex((r) => r.id === target.value.id);
    if (i >= 0) rules.value[i] = { ...rules.value[i], is_active: false, revision: rules.value[i].revision + 1 };
    target.value = null;
    showToast("Правило удалено");
  } catch (e) {
    deleteError.value = e.message;
  } finally {
    deleting.value = false;
  }
}
onMounted(load);
</script>
<style scoped>
.ad-automation-intro {
  display: flex;
  gap: 18px;
  align-items: flex-start;
}
.ad-automation-intro > svg {
  color: #b9daf5;
  flex: none;
  margin-top: 3px;
}
.ad-automation-intro p {
  color: var(--ad-muted);
  font-size: 14px;
  margin: 8px 0 0;
  max-width: 850px;
}
.ad-rule-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 18px;
}
.ad-rule-grid h2 {
  font-size: 18px;
  overflow-wrap: anywhere;
  margin: 0;
}
.ad-rule-flow {
  display: flex;
  align-items: center;
  gap: 18px;
  padding: 17px;
  background: #ffffff03;
  border: 1px solid var(--ad-line);
  border-radius: 13px;
  font-size: 12px;
  color: var(--ad-muted);
}
.ad-rule-flow strong {
  display: inline-block;
  margin-top: 6px;
  font-size: 18px;
  color: var(--ad-text);
  font-weight: 550;
}
.ad-rule-message p {
  margin: 8px 0 0;
  color: #c2cfdf;
  font-size: 13px;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  max-height: 130px;
  overflow: auto;
}
@media (max-width: 1100px) {
  .ad-rule-grid {
    grid-template-columns: 1fr;
  }
}
</style>
