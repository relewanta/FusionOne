<template>
  <AdminPage
    title="Обзор сервиса"
    eyebrow="РАБОЧЕЕ ПРОСТРАНСТВО"
    description="Клиенты, подтверждённые платежи и состояние подписок."
  >
    <template #actions
      ><button
        class="ad-button ad-secondary"
        type="button"
        :disabled="loading"
        @click="load"
      >
        <AdminIcon name="refresh" :size="17" />Обновить
      </button></template
    >
    <div class="ad-operation-alerts">
    <section class="ad-system-alert" :class="systemState" role="status" aria-live="polite">
      <AdminIcon
        class="ad-system-alert-icon"
        :name="systemLoading ? 'spinner' : systemError || attentionCount === null ? 'alert' : attentionCount ? 'alert' : 'check-circle'"
        :class="{ 'ad-spin': systemLoading }"
        :size="21"
      />
      <div class="ad-system-alert-copy">
        <strong v-if="systemLoading">Проверяем очередь операций</strong>
        <template v-else-if="systemError || attentionCount === null">
          <strong>Не удалось проверить очередь</strong>
          <small>Повторите проверку, чтобы обновить состояние.</small>
        </template>
        <template v-else-if="attentionCount">
          <strong>{{ attentionCount }} {{ attentionCount === 1 ? 'операция требует' : 'операции требуют' }} внимания</strong>
          <small>Есть платежи и изменения доступа, ожидающие проверки.</small>
        </template>
        <template v-else-if="automaticCount">
          <strong>Очередь под контролем</strong>
          <small>Автоматически проверяются {{ automaticCount }} VPN-операции.</small>
        </template>
        <template v-else>
          <strong>Очередь операций чиста</strong>
          <small>Незавершённых задач, требующих проверки, нет.</small>
        </template>
      </div>
      <button
        v-if="systemError || attentionCount === null"
        class="ad-system-alert-action"
        type="button"
        :disabled="systemLoading"
        @click="loadOperations"
      >Повторить <AdminIcon name="arrow-right" :size="16" /></button>
      <button
        v-else-if="attentionCount"
        class="ad-system-alert-action"
        type="button"
        @click="openMaintenance"
      >Показать список <AdminIcon name="arrow-right" :size="16" /></button>
    </section>
    <section class="ad-task-alerts" aria-label="Открытые обращения и задачи">
      <button
        class="ad-system-alert ad-task-alert"
        :class="openTicketsCount ? 'attention' : 'clear'"
        type="button"
        :aria-label="`Открыть поддержку. Открытых обращений: ${number(openTicketsCount)}`"
        @click="openSupport"
      >
        <AdminIcon class="ad-system-alert-icon" name="headset" :size="21" />
        <span class="ad-system-alert-copy">
          <strong>{{ supportAlertTitle }}</strong>
          <small>Поддержка</small>
        </span>
        <span class="ad-system-alert-action">Открыть <AdminIcon name="arrow-right" :size="16" /></span>
      </button>
      <button
        class="ad-system-alert ad-task-alert"
        :class="paymentTasksLoading || paymentTaskCount === null ? 'unknown' : paymentTaskCount ? 'attention' : 'clear'"
        type="button"
        :aria-label="`Открыть платежи. ${paymentTaskCount === null ? 'Количество задач неизвестно' : `Задач требуют внимания: ${number(paymentTaskCount)}`}`"
        @click="openPayments"
      >
        <AdminIcon class="ad-system-alert-icon" name="credit-card" :size="21" />
        <span class="ad-system-alert-copy">
          <strong>{{ paymentAlertTitle }}</strong>
          <small>Платежи и сообщения сервиса</small>
        </span>
        <span class="ad-system-alert-action">Открыть <AdminIcon name="arrow-right" :size="16" /></span>
      </button>
    </section>
    </div>
    <nav class="ad-tabs" aria-label="Период статистики">
      <button
        v-for="p in periods"
        :key="p.id"
        :aria-pressed="period === p.id"
        @click="period = p.id"
      >
        {{ p.label }}
      </button>
    </nav>
    <AdminState
      v-if="loading && !stats"
      loading
      title="Загружаем показатели…"
    />
    <AdminState
      v-if="error"
      error
      title="Показатели недоступны"
      :description="error"
      retry
      @retry="load"
    />
    <template v-if="stats"
      ><div class="ad-three ad-stat-grid">
        <article class="ad-card ad-stat-card ad-stat-featured">
          <div class="ad-between">
            <span>Платежи за период</span
            ><AdminIcon name="credit-card" :size="20" />
          </div>
          <strong>{{ money(current.revenue) }} ₽</strong
          ><span class="ad-stat-diff"
            >{{ signed(current.revenue_diff) }} ₽ {{ comparison }}</span
          >
          <p>{{ periods.find((p) => p.id === period).description }}</p>
        </article>
        <article class="ad-card ad-stat-card">
          <div class="ad-between">
            <span>Новые клиенты</span><AdminIcon name="users" :size="20" />
          </div>
          <strong>{{ number(current.users) }}</strong
          ><span class="ad-stat-diff"
            >{{ signed(current.users_diff) }} {{ comparison }}</span
          >
          <p>Аккаунты, созданные за выбранный период.</p>
        </article>
        <article class="ad-card ad-stat-card">
          <div class="ad-between">
            <span>Активные подписки</span
            ><AdminIcon name="shield-check" :size="20" />
          </div>
          <strong>{{ number(stats.active_users) }}</strong
          ><span class="ad-stat-diff">{{ percent }}% от всех аккаунтов</span>
          <p>Подписка действует сейчас, аккаунт включён.</p>
        </article>
      </div>
      <R1FinancialSummary :show-settings="false" />
      <div class="ad-dashboard-grid">
        <article class="ad-card ad-stack">
          <div>
            <h2>Клиентская база</h2>
            <p class="ad-caption">Состояние подписок на текущий момент.</p>
          </div>
          <div class="ad-customer-total">
            <strong>{{ number(stats.total_users) }}</strong
            ><span>аккаунтов всего</span>
          </div>
          <div
            class="ad-distribution"
            role="img"
            :aria-label="
              'Активных ' + stats.active_users + ' из ' + stats.total_users
            "
          >
            <span :style="{ width: percent + '%' }" />
          </div>
          <div class="ad-between ad-caption">
            <span
              ><i class="ad-legend-dot" />Активны ·
              {{ number(stats.active_users) }}</span
            ><span
              >Неактивны ·
              {{
                number(Math.max(0, stats.total_users - stats.active_users))
              }}</span
            >
          </div>
          <button
            class="ad-button ad-secondary"
            @click="router.replace({ query: { tab: 'users' } })"
          >
            Открыть клиентов
          </button>
        </article>
        <article class="ad-card ad-stack">
          <div class="ad-summary-heading">
            <h2>За всё время</h2>
            <AdminTooltip label="Как рассчитываются показатели">
              Источник — платежи со статусом «Оплачен» или «Выполнен». Сервер
              обновляет кеш показателей не реже чем раз в 3 минуты.
            </AdminTooltip>
          </div>
          <div class="ad-summary-line">
            <span>Подтверждённые платежи</span
            ><strong>{{ money(stats.total_revenue) }} ₽</strong>
          </div>
          <div class="ad-summary-line">
            <span>Выручка на зарегистрированный аккаунт</span
            ><strong
              >{{
                stats.total_users
                  ? money(stats.total_revenue / stats.total_users)
                  : "—"
              }}{{ stats.total_users ? " ₽" : "" }}</strong
            >
          </div>
        </article>
      </div>
      <p class="ad-caption">
        Обновлено {{ updated }}
      </p>
    </template>
  </AdminPage>
</template>
<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from "vue";
import { useRouter } from "vue-router";
import { useSupport } from "@/composables/useSupport";
import api, { adminSettingsApi } from "@/api";
import AdminPage from "./shared/AdminPage.vue";
import AdminState from "./shared/AdminState.vue";
import AdminIcon from "./shared/AdminIcon.vue";
import AdminTooltip from "./shared/AdminTooltip.vue";
import R1FinancialSummary from "./R1FinancialSummary.vue";
import { paymentNeedsAttention, refundNeedsAttention, vpnIsPending, vpnNeedsOwnerAttention } from "./ownerOperationsModel.mjs";
import { paymentCaseNotices, paymentCasePage } from "./paymentCaseNoticeModel.mjs";
const router = useRouter(),
  stats = ref(null),
  loading = ref(false),
  error = ref(""),
  updated = ref(""),
  period = ref("month");
const operations = ref(null), systemLoading = ref(false), systemError = ref("");
const paymentCases = ref(null), paymentTasksLoading = ref(false), paymentTasksError = ref(false);
const { openTicketsCount } = useSupport();
let paymentTasksTimer, paymentTasksActive = true;
function taskCountText(count, one, few, many, tail = '') {
  const mod10 = count % 10, mod100 = count % 100;
  const word = mod10 === 1 && mod100 !== 11 ? one : mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14) ? few : many;
  return `${number(count)} ${word}${tail}`;
}
const supportAlertTitle = computed(() => openTicketsCount.value
  ? taskCountText(openTicketsCount.value, 'открытое обращение', 'открытых обращения', 'открытых обращений')
  : 'Открытых обращений нет');
const paymentAlertTitle = computed(() => paymentTasksLoading.value
  ? 'Проверяем платёжные задачи'
  : paymentTaskCount.value === null
    ? 'Не удалось проверить задачи'
    : paymentTaskCount.value
      ? taskCountText(paymentTaskCount.value, 'задача требует', 'задачи требуют', 'задач требуют', ' внимания')
      : 'Платёжных задач нет');
const paymentTaskCount = computed(() => {
  if (operations.value?.schema_version !== 1 || !paymentCases.value) return null;
  return (operations.value.orders || []).filter(paymentNeedsAttention).length +
    (operations.value.refunds || []).filter(refundNeedsAttention).length +
    paymentCases.value.length;
});
const attentionCount = computed(() => {
  if (operations.value?.schema_version !== 1) return null;
  return (operations.value.projections || []).filter(vpnNeedsOwnerAttention).length +
    (operations.value.orders || []).filter(paymentNeedsAttention).length +
    (operations.value.refunds || []).filter(refundNeedsAttention).length;
});
const automaticCount = computed(() => (operations.value?.projections || []).filter(row => vpnIsPending(row) && !vpnNeedsOwnerAttention(row)).length);
const systemState = computed(() => systemError.value || attentionCount.value === null ? 'unknown' : attentionCount.value ? 'attention' : 'clear');
const periods = [
  {
    id: "day",
    label: "Сегодня",
    description: "Подтверждённые платежи с начала дня.",
  },
  {
    id: "month",
    label: "Этот месяц",
    description: "Подтверждённые платежи с начала месяца.",
  },
  {
    id: "half_year",
    label: "6 месяцев",
    description: "Подтверждённые платежи за последние 6 месяцев.",
  },
  {
    id: "year",
    label: "Этот год",
    description: "Подтверждённые платежи с начала года.",
  },
];
const current = computed(() => stats.value?.[period.value] || {});
const comparison = computed(
  () =>
    ({
      day: "к вчерашнему дню",
      month: "к предыдущему месяцу",
      half_year: "к предыдущим 6 месяцам",
      year: "к предыдущему году",
    })[period.value],
);
const percent = computed(() =>
  stats.value?.total_users
    ? Math.min(
        100,
        Math.max(
          0,
          Math.round(
            (stats.value.active_users / stats.value.total_users) * 1000,
          ) / 10,
        ),
      )
    : 0,
);
const number = (n) =>
  Number.isFinite(Number(n)) ? Number(n).toLocaleString("ru-RU") : "—";
const money = (n) =>
  Number.isFinite(Number(n))
    ? Number(n).toLocaleString("ru-RU", { maximumFractionDigits: 2 })
    : "—";
const signed = (n) => (Number(n) > 0 ? "+" + money(n) : money(n));
function openMaintenance() { router.push({ query: { tab: 'settings', section: 'maintenance', ops: 'issues' } }); }
function openSupport() { router.push({ query: { tab: 'support' } }); }
function openPayments() { router.push({ query: { tab: 'payments' } }); }
async function loadPaymentTasks() {
  if (paymentTasksLoading.value || !paymentTasksActive) return;
  paymentTasksLoading.value = true;
  paymentTasksError.value = false;
  try {
    const response = paymentCasePage(await api.get('/admin/payment-cases'));
    if (paymentTasksActive) paymentCases.value = paymentCaseNotices({ items: response.items });
  } catch {
    if (paymentTasksActive) paymentTasksError.value = true;
  } finally {
    if (paymentTasksActive) paymentTasksLoading.value = false;
  }
}
async function loadOperations() {
  if (systemLoading.value) return;
  systemLoading.value = true; systemError.value = '';
  try { const { data } = await api.get('/admin/operations'); if (data?.schema_version !== 1 || !Array.isArray(data.orders) || !Array.isArray(data.projections) || !Array.isArray(data.refunds)) throw Error('incomplete'); operations.value = data; }
  catch { systemError.value = 'unknown'; operations.value = null; }
  finally { systemLoading.value = false; }
}
async function load() {
  if (loading.value) return;
  loading.value = true;
  error.value = "";
  try {
    const { data } = await adminSettingsApi.getStats();
    if (
      !data ||
      !["total_users", "active_users", "total_revenue"].every((k) =>
        Number.isFinite(data[k]),
      )
    )
      throw Error("Сервер вернул неполные показатели.");
    stats.value = data;
    updated.value = new Date().toLocaleTimeString("ru-RU", {
      hour: "2-digit",
      minute: "2-digit",
    });
  } catch (e) {
    error.value = e.message;
  } finally {
    loading.value = false;
  }
}
onMounted(() => {
  paymentTasksActive = true;
  load();
  loadOperations();
  loadPaymentTasks();
  paymentTasksTimer = setInterval(() => {
    if (!document.hidden) loadPaymentTasks();
  }, 30000);
});
onBeforeUnmount(() => {
  paymentTasksActive = false;
  clearInterval(paymentTasksTimer);
});
</script>
<style scoped>
.ad-task-alerts{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}
.ad-operation-alerts{display:grid;gap:12px}
.ad-task-alert{width:100%;font:inherit;text-align:left;cursor:pointer;transition:filter var(--admin-kit-motion) var(--admin-kit-ease),transform var(--admin-kit-motion) var(--admin-kit-ease)}
.ad-task-alert:hover{filter:brightness(1.08)}
.ad-task-alert:active{transform:scale(.99)}
.ad-task-alert:focus-visible{outline:2px solid var(--admin-kit-accent);outline-offset:3px}
.ad-task-alert .ad-system-alert-copy strong{font-size:13px}
.ad-task-alert .ad-system-alert-action{font-size:12px}
.ad-system-alert{display:grid;grid-template-columns:24px minmax(0,1fr) auto;align-items:center;gap:12px;min-height:68px;padding:12px 15px;border:1px solid var(--ad-line);border-left:3px solid transparent;border-radius:14px;background:rgba(255,255,255,.025);color:var(--ad-text)}
.ad-system-alert-icon{color:var(--ad-muted)}
.ad-system-alert-copy{display:grid;gap:3px;min-width:0}
.ad-system-alert-copy strong{font-size:14px;font-weight:650;line-height:1.35}
.ad-system-alert-copy small{color:var(--ad-muted);font-size:12px;line-height:1.45}
.ad-system-alert-action{display:inline-flex;align-items:center;justify-content:center;gap:6px;min-height:40px;padding:0 3px;border:0;background:transparent;color:var(--admin-kit-accent);font:inherit;font-size:13px;font-weight:600;white-space:nowrap;cursor:pointer}
.ad-system-alert-action:disabled{opacity:.55;cursor:default}
.ad-system-alert-action svg{transition:transform 160ms ease}
.ad-system-alert-action:hover svg{transform:translateX(3px)}
.ad-system-alert.attention{border-color:rgba(210,163,100,.24);border-left-color:#d2a364;background:rgba(96,67,31,.16)}
.ad-system-alert.attention .ad-system-alert-icon,.ad-system-alert.attention .ad-system-alert-copy strong{color:#e7c58f}
.ad-system-alert.unknown{border-color:rgba(217,130,139,.26);border-left-color:#d9828b;background:rgba(50,33,38,.28)}
.ad-system-alert.unknown .ad-system-alert-icon,.ad-system-alert.unknown .ad-system-alert-copy strong{color:#e3a3aa}
.ad-system-alert.clear{border-color:rgba(135,185,162,.16);border-left-color:#87b9a2;background:rgba(39,66,54,.13)}
.ad-system-alert.clear .ad-system-alert-icon,.ad-system-alert.clear .ad-system-alert-copy strong{color:#a8cdb9}
@media(max-width:520px){.ad-system-alert{grid-template-columns:22px minmax(0,1fr);gap:10px;padding:12px}.ad-system-alert-action{grid-column:2;justify-self:start;min-height:34px}}
@media(max-width:760px){.ad-task-alerts{grid-template-columns:1fr}.ad-task-alert{min-height:64px}}
.ad-stat-card {
  display: flex;
  flex-direction: column;
  gap: 16px;
  min-height: 230px;
}
.ad-stat-card > .ad-between {
  color: #b9c9dc;
  font-size: 13px;
}
.ad-stat-card > strong {
  font-size: clamp(30px, 3vw, 40px);
  letter-spacing: -0.045em;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.ad-stat-featured {
  background:
    radial-gradient(ellipse at 100% 0%, #5f9bbf24, transparent 75%),
    linear-gradient(135deg, #26384b, #1c2836);
  border-color: #b9daf526;
}
.ad-stat-diff {
  color: #b3d5c7;
  font-size: 12px;
}
.ad-stat-card > p {
  font-size: 12px;
  color: var(--ad-muted);
  margin: 0;
}
.ad-dashboard-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 20px;
}
.ad-customer-total {
  display: flex;
  align-items: baseline;
  gap: 12px;
}
.ad-customer-total strong {
  font-size: 38px;
  letter-spacing: -0.04em;
  font-weight: 600;
}
.ad-customer-total span {
  font-size: 13px;
  color: var(--ad-muted);
}
.ad-distribution {
  display: flex;
  height: 10px;
  background: #ffffff0b;
  border-radius: 100px;
  overflow: hidden;
}
.ad-distribution span {
  background: linear-gradient(90deg, #8dafcf, #c4def3);
  border-radius: 100px;
  min-width: 0;
  transition: width 0.25s;
}
.ad-legend-dot {
  display: inline-block;
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #b9daf5;
  margin-right: 5px;
}
.ad-summary-line {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 20px;
  padding: 18px 0;
  border-bottom: 1px solid var(--ad-line);
  font-size: 13px;
  color: var(--ad-muted);
}
.ad-summary-line strong {
  font-size: 21px;
  font-weight: 550;
  white-space: nowrap;
  letter-spacing: -0.03em;
  color: var(--ad-text);
}
.ad-summary-heading{display:flex;align-items:center;justify-content:flex-start;gap:8px}
.ad-summary-heading h2{margin:0}
.ad-summary-line:last-of-type{padding-bottom:0;border-bottom:0}
@media (max-width: 1100px) {
  .ad-stat-grid {
    grid-template-columns: 1fr 1fr;
  }
  .ad-stat-card:last-child {
    grid-column: 1/-1;
    min-height: 180px;
  }
  .ad-dashboard-grid {
    grid-template-columns: 1fr;
  }
}
@media (max-width: 767px) {
  .ad-stat-grid {
    grid-template-columns: 1fr;
  }
  .ad-stat-card {
    min-height: 200px;
  }
  .ad-stat-card:last-child {
    grid-column: auto;
  }
  .ad-summary-line {
    align-items: flex-start;
    flex-direction: column;
    gap: 8px;
  }
}
</style>
