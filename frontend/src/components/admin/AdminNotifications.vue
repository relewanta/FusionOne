<template>
  <AdminPage
    title="Уведомления"
    eyebrow="ОБЩЕНИЕ С КЛИЕНТАМИ"
    description="Напоминайте вовремя, помогайте после оплаты и проверяйте доставку."
  >
    <template #actions
      ><button
        class="ad-button ad-secondary"
        :disabled="loading || saving"
        @click="dirty ? (discardOpen = true) : load()"
      >
        <AdminIcon name="refresh" :size="17" />Обновить</button
      ><button
        class="ad-button ad-primary"
        :disabled="!dirty || saving || loading"
        @click="save"
      >
        {{ saving ? 'Сохраняем…' : 'Сохранить изменения' }}
      </button></template
    >
    <p v-if="error" class="ad-notice danger" role="alert">{{ error }}</p>
    <p v-if="success" class="ad-notice" role="status" aria-live="polite">
      {{ success }}
    </p>
    <AdminState
      v-if="loading && !loaded"
      loading
      title="Загружаем уведомления…"
    />
    <template v-if="loaded">
      <div class="ad-table-wrap notification-metrics-table">
        <table aria-label="Показатели сценариев за 30 дней" class="ad-table">
          <thead>
            <tr>
              <th scope="col">Показатель</th>
              <th scope="col">Количество</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="metric in metricItems" :key="metric.key">
              <th scope="row">{{ metric.label }}</th>
              <td>{{ metrics[metric.key] || 0 }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="ad-caption">
        За 30 дней: автоматические сценарии подписки и покупок. «Доставлено» —
        сервис принял сообщение, это не подтверждение прочтения. Продления
        учитываются после перехода из уведомления в течение 7 дней; это не
        доказательство причины покупки.
      </p>
      <nav class="ad-tabs" aria-label="Разделы уведомлений">
        <button :aria-pressed="tab === 'scenarios'" @click="tab = 'scenarios'">
          Сценарии</button
        ><button :aria-pressed="tab === 'history'" @click="tab = 'history'">
          История доставки
        </button>
      </nav>
      <section
        v-show="tab === 'scenarios'"
        class="notification-workspace"
        aria-label="Настройка сценариев"
      >
        <div class="notification-scenario-panel">
          <p class="ad-caption notification-scenario-help">
            Это заданные в системе правила автоматических уведомлений: они
            запускаются по сроку подписки или событию покупки. Переключатель
            меняет правило; чтобы применить его, нажмите «Сохранить изменения»
            сверху. Отправленные сообщения — во вкладке «История доставки».
          </p>
          <div
            class="notification-scenarios"
            aria-label="Автоматические сценарии"
          >
            <div
              v-for="scenario in orderedScenarios"
              :key="scenario.id"
              class="notification-scenario-row"
              :class="{ selected: selectedId === scenario.id }"
            >
              <button
                type="button"
                class="notification-scenario-select"
                :aria-pressed="selectedId === scenario.id"
                @click="selectedId = scenario.id"
              >
                <span>
                  <strong>{{ title(scenario.id) }}</strong>
                  <small>{{ timing(scenario) }}</small>
                </span>
              </button>
              <label class="notification-scenario-toggle">
                <input
                  v-model="scenario.enabled"
                  type="checkbox"
                  role="switch"
                  :disabled="saving"
                  :aria-label="title(scenario.id)"
                />
              </label>
            </div>
          </div>
        </div>
        <div v-if="selected" class="ad-card notification-editor">
          <div class="ad-between">
            <h2 class="ad-section-title">{{ title(selected.id) }}</h2>
          </div>
          <p class="ad-caption">{{ descriptions[selected.id] }}</p>
          <label v-if="timed.includes(selected.id)" class="notification-field"
            >{{
              selected.id === 'winback'
                ? 'Через сколько часов после окончания'
                : selected.id === 'setup_help'
                  ? 'Через сколько часов после покупки'
                  : 'За сколько часов до окончания'
            }}<input
              v-model.number="selected.hours"
              type="number"
              min="1"
              :max="selected.id === 'winback' ? 2160 : 168"
              :disabled="saving"
          /></label>
          <label class="notification-field"
            >Текст сообщения<textarea
              v-model="selected.body"
              rows="6"
              maxlength="2000"
              :disabled="saving"
            />
          </label>
          <p class="ad-caption">
            Обычный текст без HTML. Переменные: <code>{date}</code>,
            <code>{time}</code>, <code>{remaining_gb}</code>. Дата и время — в
            часовом поясе клиента.
          </p>
          <div class="notification-field-grid">
            <label class="notification-field"
              >Текст кнопки<input
                v-model="selected.button"
                maxlength="64"
                :disabled="saving" /></label
            ><label class="notification-field"
              >Куда ведёт кнопка<select
                v-model="selected.action"
                :disabled="saving"
              >
                <option value="billing">Подписки и оплата</option>
                <option value="setup">Инструкция подключения</option>
                <option value="home">Главная кабинета</option>
                <option value="bypass">Пакеты трафика</option>
                <option value="support">Переписка с поддержкой</option>
              </select></label
            >
          </div>
          <section
            class="notification-preview"
            aria-label="Предпросмотр сообщения"
          >
            <span>ПРЕДПРОСМОТР · ПРИМЕР</span>
            <p>{{ preview }}</p>
            <div>{{ selected.button }}</div>
          </section>
          <p class="ad-caption">
            После продления прежние напоминания отменяются. После простоя
            отправляется только актуальное. При ошибках доставки выполняются
            повторные попытки. Подтверждения оплаты не зависят от настроек
            напоминаний клиента.
          </p>
        </div>
      </section>
      <section
        v-show="tab === 'history'"
        class="ad-stack"
        aria-label="Журнал уведомлений"
      >
        <div class="ad-toolbar">
          <label class="notification-field"
            >Статус<select v-model="status" @change="filterHistory">
              <option value="">Все статусы</option>
              <option value="sent">Доставлено</option>
              <option value="pending">Ожидает отправки</option>
              <option value="failed">Не доставлено</option>
              <option value="cancelled">Отменено</option>
            </select></label
          ><label class="notification-field"
            >Сценарий<select v-model="kind" @change="filterHistory">
              <option value="">Все сценарии</option>
              <option
                v-for="item in orderedScenarios"
                :key="item.id"
                :value="item.id"
              >
                {{ title(item.id) }}
              </option>
              <option value="support_reply">Ответ поддержки</option>
              <option value="bypass_exhausted">Трафик закончился</option>
              <option value="automation">Автоматизация</option>
            </select></label
          >
        </div>
        <p class="ad-caption">
          Здесь также отображаются ответы поддержки и уведомления об окончании
          трафика. Полученные ответы остаются в кабинете, даже если внешние
          уведомления отключены.
        </p>
        <AdminState
          v-if="!history.length && !loading"
          title="Уведомлений пока нет"
          description="Сообщения появятся здесь при покупке или наступлении срока сценария."
        />
        <ol class="notification-history">
          <li v-for="item in history" :key="item.key" class="ad-card">
            <div class="ad-between">
              <strong>{{ title(item.kind) }}</strong><span
                class="ad-badge"
                :class="item.status === 'sent' ? 'positive' : ''"
                >{{ statuses[item.status] || item.status }}</span
              >
            </div>
            <p>
              {{ item.user || item.user_id }} ·
              {{ formatDate(item.created_at) }}
            </p>
            <p v-if="item.body" class="notification-history-body">
              {{ plainBody(item.body) }}
            </p>
            <small
              >Попыток: {{ item.attempts
              }}<template v-if="item.clicked"> · Был переход</template
              ><template v-if="item.converted">
                · Подписка оплачена после перехода</template
              ></small
            >
            <p v-if="item.error" class="ad-caption">{{ item.error }}</p>
          </li>
        </ol>
        <div class="ad-between">
          <button
            class="ad-button ad-secondary"
            :disabled="page === 1 || loading"
            @click="changePage(-1)"
          >
            Назад</button
          ><span class="ad-caption">Страница {{ page }}</span
          ><button
            class="ad-button ad-secondary"
            :disabled="!hasMore || loading"
            @click="changePage(1)"
          >
            Далее
          </button>
        </div>
      </section>
      <aside class="ad-card">
        <h2 class="ad-section-title">Предложения — по согласию</h2>
        <p class="ad-caption">
          Подписаны на предложения: {{ metrics.marketing_subscribers || 0 }}.
          Маркетинговые рассылки и предложение вернуться получают только
          согласившиеся клиенты. Согласие включается в настройках уведомлений и
          может быть отозвано. Бонусы и скидки автоматически не назначаются.
        </p>
      </aside>
    </template>
    <AdminConfirm
      v-model="discardOpen"
      title="Загрузить актуальные настройки?"
      description="Несохранённые изменения будут отменены. После загрузки можно внести их заново."
      confirm-label="Загрузить"
      :danger="false"
      :busy="loading || saving"
      @confirm="reloadScenarios"
    />
    <AdminConfirm
      v-model="leaveOpen"
      title="Выйти без сохранения?"
      description="Изменения сценариев ещё не сохранены."
      confirm-label="Выйти"
      :busy="saving"
      @confirm="leave"
    />
  </AdminPage>
</template>
<script setup>
import { ref, computed, onMounted, onBeforeUnmount } from 'vue'
import { adminNotificationsApi } from '@/api'
import AdminPage from './shared/AdminPage.vue'
import AdminState from './shared/AdminState.vue'
import AdminIcon from './shared/AdminIcon.vue'
import AdminConfirm from './shared/AdminConfirm.vue'
import { useAdminDraft } from '@/composables/useAdminDraft'
const scenarios = ref([]),
  original = ref(''),
  revision = ref(''),
  history = ref([]),
  metrics = ref({}),
  loaded = ref(false),
  loading = ref(false),
  saving = ref(false),
  error = ref(''),
  success = ref(''),
  selectedId = ref('expiry_72h'),
  tab = ref('scenarios'),
  status = ref(''),
  kind = ref(''),
  page = ref(1),
  hasMore = ref(false)
const discardOpen = ref(false)
let generation = 0
const labels = {
  expiry_72h: 'Первое напоминание',
  expiry_24h: 'Второе напоминание',
  expiry_3h: 'Последнее напоминание',
  expired: 'Подписка закончилась',
  trial_3h: 'Пробный период заканчивается',
  trial_expired: 'Пробный период закончился',
  purchase_first: 'Первая покупка подписки',
  purchase_renewal: 'Продление подписки',
  purchase_device: 'Покупка устройства',
  purchase_traffic: 'Покупка трафика',
  bypass_low: 'Осталось мало трафика',
  setup_help: 'Помощь с настройкой',
  winback: 'Предложение вернуться',
  support_reply: 'Ответ поддержки',
  bypass_exhausted: 'Трафик закончился',
  automation: 'Автоматизация',
}
const descriptions = {
  expiry_72h:
    'По умолчанию за 3 дня. Раннее продление сохраняет оставшиеся дни.',
  expiry_24h: 'Второе напоминание только тем, кто ещё не продлил.',
  expiry_3h: 'Последнее предупреждение перед окончанием доступа.',
  expired:
    'Одно сообщение после окончания. Старые подписки не получают сообщение задним числом.',
  trial_3h: 'У пробного периода только одно предварительное напоминание.',
  trial_expired: 'Одно сообщение после завершения пробного периода.',
  purchase_first: 'После подтверждённой оплаты и активации доступа.',
  purchase_renewal: 'Подтверждение продления с новой датой.',
  purchase_device: 'После успешного добавления устройства.',
  purchase_traffic: 'После начисления купленного пакета.',
  bypass_low:
    'Один раз, когда остаток не больше 20% последнего пополнения. После новой покупки порог рассчитывается заново.',
  setup_help:
    'Один раз после покупки, если шаги первоначальной настройки не отмечены завершёнными. Это не проверка фактического подключения VPN.',
  winback:
    'Одно предложение после окончания доступа. Только при согласии на предложения, без автоматических скидок.',
}
const timed = [
  'expiry_72h',
  'expiry_24h',
  'expiry_3h',
  'trial_3h',
  'setup_help',
  'winback',
]
const metricItems = [
  { key: 'sent', label: 'Доставлено' },
  { key: 'pending', label: 'Ожидают' },
  { key: 'failed', label: 'Не доставлено' },
  { key: 'clicked', label: 'Переходы' },
  { key: 'converted', label: 'Продления после перехода' },
]
const statuses = {
  sent: 'Доставлено',
  pending: 'Ожидает',
  failed: 'Не доставлено',
  cancelled: 'Отменено',
}
const title = (id) => labels[id] || id
const orderedScenarios = computed(() =>
  Object.keys(labels).flatMap((id) =>
    scenarios.value.filter((s) => s.id === id),
  ),
)
const selected = computed(() =>
  scenarios.value.find((s) => s.id === selectedId.value),
)
const dirty = computed(
  () => loaded.value && JSON.stringify(scenarios.value) !== original.value,
)
const preview = computed(() =>
  (selected.value?.body || '')
    .replaceAll('{date}', '24.10.2026')
    .replaceAll('{time}', '18:30 (Europe/Moscow)')
    .replaceAll('{remaining_gb}', '2,0'),
)
const { leaveOpen, leave } = useAdminDraft(dirty, () => saving.value)
function timing(s) {
  if (s.id === 'winback' || s.id === 'setup_help') return `Через ${s.hours} ч`
  if (timed.includes(s.id)) return `За ${s.hours} ч`
  return s.id === 'bypass_low' ? 'При малом остатке' : 'По событию'
}
function formatDate(value) {
  return new Date(value).toLocaleString('ru-RU', {
    dateStyle: 'short',
    timeStyle: 'short',
  })
}
function plainBody(value) {
  const doc = new DOMParser().parseFromString(value, 'text/html')
  return doc.body.textContent || ''
}
async function load(preserve = false) {
  const epoch = ++generation
  loading.value = true
  error.value = ''
  try {
    const { data } = await adminNotificationsApi.get({
      status: status.value,
      kind: kind.value,
      page: page.value,
    })
    if (epoch !== generation) return
    if (!Array.isArray(data.scenarios) || !Array.isArray(data.history))
      throw Error('Не удалось прочитать ответ сервера.')
    if (!preserve || !loaded.value) {
      if (typeof data.revision !== 'string' || !data.revision)
        throw Error(
          'Не удалось прочитать revision сценариев. Перезагрузите их.',
        )
      scenarios.value = data.scenarios
      revision.value = data.revision
      original.value = JSON.stringify(data.scenarios)
    }
    metrics.value = data.metrics || {}
    history.value = data.history
    hasMore.value = data.has_more
    loaded.value = true
  } catch (e) {
    if (epoch === generation) error.value = e.message
  } finally {
    if (epoch === generation) loading.value = false
  }
}
async function save() {
  if (saving.value || !dirty.value) return
  saving.value = true
  error.value = ''
  success.value = ''
  try {
    await adminNotificationsApi.save(scenarios.value, revision.value)
    await load()
    if (!error.value)
      success.value =
        'Сценарии сохранены. Новые сообщения будут отправляться с этими настройками.'
  } catch (e) {
    error.value = e.message
  } finally {
    saving.value = false
  }
}
function filterHistory() {
  page.value = 1
  load(true)
}
function reloadScenarios() {
  discardOpen.value = false
  load()
}
function changePage(delta) {
  page.value += delta
  load(true)
}
onMounted(() => load())
onBeforeUnmount(() => {
  generation++
})
</script>
<style scoped>
.notification-metrics-table .ad-table {
  table-layout: fixed;
}
.notification-metrics-table .ad-table th:first-child {
  width: 68%;
}
.notification-metrics-table .ad-table th:last-child {
  width: 32%;
}
.notification-metrics-table .ad-table th,
.notification-metrics-table .ad-table td {
  padding: 12px 16px;
}
.notification-metrics-table .ad-table thead th {
  border-bottom: 1px solid var(--admin-kit-line-soft, var(--ad-line));
  background: rgba(255, 255, 255, 0.025);
}
.notification-metrics-table .ad-table tbody th,
.notification-metrics-table .ad-table tbody td {
  border: 0;
  border-bottom: 1px solid var(--admin-kit-line-soft, var(--ad-line));
  background: transparent;
}
.notification-metrics-table .ad-table tbody tr:last-child > * {
  border-bottom: 0;
}
.notification-metrics-table .ad-table th:last-child,
.notification-metrics-table .ad-table td:last-child {
  border-left: 1px solid var(--admin-kit-line-soft, var(--ad-line));
}
.notification-metrics-table .ad-table th[scope='row'] {
  font-size: 14px;
  font-weight: 500;
  color: var(--ad-text);
  text-align: left;
}
.notification-metrics-table .ad-table td,
.notification-metrics-table .ad-table th:last-child {
  text-align: right;
}
.notification-metrics-table .ad-table td {
  font-variant-numeric: tabular-nums;
  font-size: 16px;
  font-weight: 600;
}
.notification-workspace {
  display: grid;
  grid-template-columns: minmax(230px, 0.7fr) minmax(0, 1.6fr);
  gap: 20px;
  align-items: start;
}
.notification-scenarios {
  display: grid;
  gap: 5px;
}
.notification-scenario-panel {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.notification-scenario-help {
  margin: 0;
}
.notification-scenario-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-width: 0;
  padding: 6px 8px;
  border: 1px solid transparent;
  border-radius: 12px;
}
.notification-scenario-row.selected {
  border-color: var(--ad-line);
  background: var(--ad-surface-2, #ffffff08);
}
.notification-scenario-select {
  display: flex;
  flex: 1;
  align-items: center;
  min-width: 0;
  min-height: 52px;
  text-align: left;
  background: transparent;
  color: var(--ad-text);
}
.notification-scenario-select:focus-visible,
.notification-scenario-toggle input:focus-visible {
  outline: 2px solid var(--ad-blue);
  outline-offset: 3px;
}
.notification-scenario-toggle {
  display: flex;
  flex: none;
  align-items: center;
  gap: 7px;
  min-height: 44px;
  padding: 0 6px;
  color: var(--ad-muted);
  font-size: 12px;
  cursor: pointer;
}
.notification-scenario-toggle input {
  position: relative;
  width: 34px;
  height: 20px;
  flex: none;
  margin: 0;
  appearance: none;
  border: 1px solid var(--ad-line);
  border-radius: 999px;
  background: var(--ad-raised);
  cursor: pointer;
  transition:
    background-color 140ms ease,
    border-color 140ms ease;
}
.notification-scenario-toggle input::after {
  position: absolute;
  top: 3px;
  left: 3px;
  width: 12px;
  height: 12px;
  border-radius: 50%;
  background: var(--ad-muted);
  content: '';
  transition:
    background-color 140ms ease,
    transform 140ms ease;
}
.notification-scenario-toggle input:checked {
  border-color: #4a8069;
  background: #254136;
}
.notification-scenario-toggle input:checked::after {
  transform: translateX(14px);
  background: #b7ead1;
}
.notification-scenario-toggle input:disabled {
  cursor: not-allowed;
  opacity: 0.6;
}
.notification-scenarios strong,
.notification-scenarios small {
  display: block;
}
.notification-scenarios strong {
  font-size: 13px;
  font-weight: 550;
}
.notification-scenarios small {
  font-size: 12px;
  margin-top: 5px;
  color: var(--ad-muted);
}
.notification-editor {
  display: grid;
  gap: 17px;
  min-width: 0;
}
.notification-field {
  display: grid;
  gap: 8px;
  min-width: 0;
  font-size: 13px;
  color: var(--ad-muted);
}
.notification-field input,
.notification-field textarea,
.notification-field select {
  width: 100%;
  min-width: 0;
  max-width: 100%;
  border: 1px solid var(--ad-line);
  border-radius: 10px;
  background-color: #10161e;
  color: var(--ad-text);
  padding: 11px;
  font: inherit;
  font-size: 14px;
  min-height: 44px;
}
.notification-field textarea {
  resize: vertical;
  line-height: 1.65;
}
.notification-field-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 14px;
}
.notification-preview {
  border: 1px solid var(--admin-kit-line, var(--ad-line));
  background: var(--admin-kit-card, var(--ad-surface));
  padding: 20px;
  border-radius: 14px;
  min-width: 0;
}
.notification-preview > span {
  font-size: 10px;
  letter-spacing: 0.1em;
  color: var(--admin-kit-muted, var(--ad-muted));
}
.notification-preview p {
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-size: 15px;
  line-height: 1.7;
  margin: 14px 0 20px;
  color: var(--admin-kit-text, var(--ad-text));
}
.notification-preview > div {
  padding: 12px;
  background: linear-gradient(145deg, #bec0df, #aeb1d6);
  color: #17181c;
  text-align: center;
  border-radius: 8px;
  font-size: 14px;
  overflow-wrap: anywhere;
}
.notification-history {
  list-style: none;
  padding: 0;
  display: grid;
  gap: 10px;
}
.notification-history li {
  min-width: 0;
  overflow-wrap: anywhere;
}
.notification-history p {
  font-size: 13px;
  line-height: 1.6;
  color: var(--ad-muted);
  margin: 10px 0;
}
.notification-history small {
  color: var(--ad-muted);
  font-size: 12px;
}
.notification-history-body {
  white-space: pre-wrap;
}
.notification-field :focus-visible {
  outline: 2px solid var(--admin-kit-accent, var(--ad-blue));
  outline-offset: 3px;
}
@media (max-width: 1000px) {
  .notification-workspace {
    grid-template-columns: 1fr;
  }
  .notification-scenarios {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
@media (max-width: 540px) {
  .notification-field-grid {
    grid-template-columns: 1fr;
  }
  .notification-scenarios {
    grid-template-columns: 1fr;
  }
  .notification-field input,
  .notification-field select,
  .notification-field textarea {
    font-size: 16px;
  }
  .notification-preview {
    padding: 16px;
  }
}
</style>
