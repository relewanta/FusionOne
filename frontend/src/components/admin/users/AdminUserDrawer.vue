<template>
  <BaseDrawer
    :model-value="modelValue"
    :title="user ? 'ID: ' + user.id : 'Клиент'"
    icon="ph-user"
    sm-width="560px"
    hide-header-divider
    @update:model-value="$emit('update:modelValue', $event)"
    ><template #title>
      <button
        v-if="user"
        type="button"
        class="ad-drawer-id"
        :aria-label="copied ? 'Внутренний ID скопирован' : 'Скопировать внутренний ID'"
        @click="copyID"
      >
        <span>{{ user.id }}</span>
        <AdminIcon :name="copied ? 'check' : 'copy'" :size="15" />
      </button>
      <span v-else>Клиент</span>
    </template>
    <template v-if="user"
      ><div class="ad-user-details">
        <section class="ad-user-identity" aria-label="Профиль клиента">
          <div class="ad-user-contact-row">
            <h2 class="ad-customer-name">
              {{ user.username ? "@" + user.username : "Telegram username не указан" }}
            </h2>
            <span v-if="user.telegram_id" class="ad-user-telegram"
              >TG {{ user.telegram_id }}</span
            >
            <a
              v-if="user.username"
              :href="'https://t.me/' + encodeURIComponent(user.username)"
              target="_blank"
              rel="noopener noreferrer"
              class="ad-icon-button"
              aria-label="Открыть профиль Telegram"
              ><AdminIcon name="arrow-up-right" :size="19"
            /></a>
          </div>
          <p v-if="user.email" class="ad-user-email">{{ user.email }}</p>
          <p v-if="copyError" role="alert" class="ad-caption">
            {{ copyError }}
          </p>
        </section>
        <div class="ad-user-divider" aria-hidden="true"></div>
        <section class="ad-user-summary" aria-label="Подписка и устройства">
          <article class="ad-user-metric">
            <span class="ad-caption">Подписка</span>
            <div class="ad-user-status">
              <span class="ad-badge" :class="active ? 'positive' : ''">{{
                active
                  ? "Активна"
                  : user.is_active === false
                    ? "Аккаунт отключён"
                    : "Неактивна"
              }}</span>
              <strong>{{ dateLabel }}</strong>
            </div>
            <button
              v-if="isAdmin"
              class="ad-button ad-danger"
              @click="$emit('openAction', 'days')"
            >
              Изменить срок
            </button>
          </article>
          <article class="ad-user-metric">
            <span class="ad-caption">Лимит устройств</span>
            <strong class="ad-device-count">{{ user.devices || 3 }}</strong>
            <button
              v-if="isAdmin"
              class="ad-button ad-danger"
              @click="$emit('openAction', 'devices')"
            >
              Изменить лимит
            </button>
          </article>
        </section>
        <button
          v-if="isAdmin"
          type="button"
          class="ad-button ad-secondary ad-user-maintenance"
          @click="$emit('open-maintenance')"
        >
          Проблемы с доступом или VPN
        </button>
        <div class="ad-user-divider" aria-hidden="true"></div>
        <p v-if="!isAdmin" class="ad-caption">
          Изменять подписки и лимиты может только администратор. Оператору
          доступен просмотр и поддержка.
        </p>
        <section class="ad-user-history" aria-label="История клиента">
          <div class="ad-between">
            <h2 class="ad-history-heading">Платежи и действия</h2>
            <button
              type="button"
              class="ad-icon-button"
              aria-label="Обновить историю клиента"
              :disabled="historyLoading"
              @click="$emit('retryHistory')"
            >
              <AdminIcon name="refresh" :size="17" />
            </button>
          </div>
          <AdminState
            v-if="historyLoading"
            loading
            title="Загружаем историю…"
          /><AdminState
            v-else-if="historyError"
            error
            title="История недоступна"
            :description="historyError"
            retry
            @retry="$emit('retryHistory')"
          /><template v-else
            ><article
              v-for="(item, index) in history"
              :key="index"
              class="ad-history-item"
            >
              <AdminIcon
                class="ad-history-symbol"
                :name="item.type === 'finance' ? 'credit-card' : 'clock'"
                :size="18"
              />
              <div>
                <div class="ad-between">
                  <strong>{{ actionLabel(item) }}</strong
                  ><strong v-if="item.amount > 0" class="ad-history-amount"
                    >{{
                      Number(item.amount).toLocaleString("ru-RU", {
                        maximumFractionDigits: 2,
                      })
                    }}
                    ₽</strong
                  >
                </div>
                <p>{{ description(item) }}</p>
                <time>{{
                  new Date(item.created_at).toLocaleString("ru-RU")
                }}</time>
              </div>
            </article>
            <AdminState
              v-if="!history.length"
              title="История пока пуста"
              description="Здесь появятся платежи и изменения подписки."
              icon="clock"
          /></template>
        </section></div></template
  ></BaseDrawer>
</template>
<script setup>
import { ref, computed } from "vue";
import BaseDrawer from "@/components/ui/BaseDrawer.vue";
import AdminIcon from "../shared/AdminIcon.vue";
import AdminState from "../shared/AdminState.vue";
const props = defineProps({
  modelValue: Boolean,
  user: Object,
  isAdmin: Boolean,
  history: { type: Array, default: () => [] },
  historyLoading: Boolean,
  historyError: String,
});
defineEmits(["update:modelValue", "openAction", "retryHistory", "openMaintenance"]);
const copied = ref(false),
  copyError = ref("");
async function copyID() {
  copyError.value = "";
  try {
    await navigator.clipboard.writeText(props.user.id);
    copied.value = true;
    setTimeout(() => {
      copied.value = false;
    }, 2000);
  } catch {
    copyError.value = "Не удалось скопировать. Выделите ID вручную.";
  }
}
const active = computed(
  () =>
    props.user?.is_active !== false &&
    Date.parse(props.user?.expire_at) > Date.now(),
);
const dateLabel = computed(() => {
  const date = Date.parse(props.user?.expire_at);
  return !Number.isFinite(date) || date <= 0
    ? "Без подписки"
    : (date > Date.now() ? "До " : "Истекла ") +
        new Date(date).toLocaleDateString("ru-RU");
});
const labels = {
  payment: "Платёж",
  admin_add_days: "Изменение срока",
  admin_set_devices: "Изменение устройств",
  buy_tariff: "Покупка подписки",
  promo: "Промокод",
  trial: "Пробный доступ",
  buy_device: "Дополнительное устройство",
};
const actionLabel = (item) =>
  labels[item.action] ||
  (item.type === "finance" ? "Платёж" : "Действие в аккаунте");
function description(item) {
  const text = item.description || "";
  if (text.startsWith("Оплата: bypass|")) return "Покупка обходного трафика";
  if (/^Оплата: [0-9a-f-]{36}/i.test(text))
    return (
      "Оплата подписки" +
      (text.includes("|") ? " · устройств: " + text.split("|").at(-1) : "")
    );
  return text;
}
</script>
<style scoped>
.ad-user-details {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-width: 0;
}
.ad-drawer-id {
  display: flex;
  align-items: center;
  flex: 1;
  min-width: 0;
  gap: 8px;
  color: var(--admin-kit-text);
  text-align: left;
  font: 550 12px/1.4 ui-monospace, SFMono-Regular, Menlo, monospace;
}
.ad-drawer-id span {
  min-width: 0;
  overflow-wrap: anywhere;
}
.ad-drawer-id :deep(svg) {
  flex: none;
  color: var(--admin-kit-muted);
}
.ad-user-identity {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 5px;
  padding: 0;
}
.ad-customer-name {
  min-width: 0;
  font-size: 16px;
  font-weight: 600;
  overflow-wrap: break-word;
  margin: 0;
}
.ad-user-contact-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px 10px;
  min-width: 0;
  width: 100%;
}
.ad-user-contact-row .ad-customer-name {
  flex: 0 1 auto;
}
.ad-user-contact-row .ad-icon-button {
  flex: none;
  width: 32px;
  height: 32px;
  min-width: 32px;
  min-height: 32px;
  margin-left: auto;
}
.ad-user-email {
  margin: 0;
  color: var(--admin-kit-muted);
  font-size: 13px;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.ad-user-telegram {
  color: var(--admin-kit-dim);
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.ad-user-summary {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
}
.ad-user-divider {
  width: 100%;
  height: 1px;
  background: var(--admin-kit-line-soft);
}
.ad-user-maintenance + .ad-user-divider {
  margin-top: -6px;
}
.ad-user-metric {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 9px;
  min-width: 0;
  padding: 0;
}
.ad-user-status {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 7px;
}
.ad-user-metric .ad-button,
.ad-user-maintenance {
  min-height: 38px;
  font-size: 12px;
  padding: 7px 11px;
}
.ad-user-metric .ad-button {
  width: 100%;
  margin-top: auto;
}
.admin-shell #admin-workspace .ad-user-maintenance {
  width: 100%;
  color: var(--admin-kit-accent);
  background: rgba(174, 177, 214, .11);
  border-color: rgba(174, 177, 214, .28);
}
.ad-user-metric strong {
  font-size: 16px;
  font-weight: 600;
}
.ad-user-metric .ad-device-count {
  font-size: 26px;
  line-height: 1.1;
}
.ad-user-history {
  display: flex;
  flex-direction: column;
  gap: 4px;
}
.ad-history-heading {
  font-size: 17px;
  font-weight: 600;
  margin: 0;
}
.ad-history-item {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 0;
  border-bottom: 1px solid var(--admin-kit-line-soft);
}
.ad-history-item:last-of-type {
  border-bottom: 0;
}
.ad-history-symbol {
  width: 19px;
  height: 19px;
  flex: none;
  margin-top: 1px;
  color: var(--admin-kit-accent);
}
.ad-history-item > div:last-child {
  flex: 1;
  min-width: 0;
}
.ad-history-item strong {
  font-size: 13px;
  font-weight: 550;
  color: var(--admin-kit-text);
}
.ad-history-item p {
  font-size: 13px;
  line-height: 1.65;
  color: var(--admin-kit-muted);
  overflow-wrap: anywhere;
  margin: 6px 0;
}
.ad-history-item time {
  font-size: 11px;
  color: var(--admin-kit-dim);
}
.ad-history-item .ad-history-amount {
  color: #b0dfca;
  white-space: nowrap;
}
@media (max-width: 380px) {
  .ad-user-summary {
    grid-template-columns: 1fr;
  }
  .ad-user-metric,
  .ad-user-metric + .ad-user-metric {
    padding: 0;
  }
  .ad-user-metric .ad-button {
    margin-top: 0;
  }
}
</style>
