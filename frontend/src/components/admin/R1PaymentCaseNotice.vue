<template>
  <section class="payment-cases" aria-labelledby="payment-cases-title">
    <header class="payment-cases-heading">
      <div class="payment-cases-title">
        <div class="payment-cases-title-line">
          <h2 id="payment-cases-title">Сообщения от платёжного сервиса</h2>
          <AdminTooltip label="Что это за сообщения?">
            Запрашивает /api/admin/payment-cases. Здесь сигналы провайдера,
            которые система не смогла автоматически сопоставить или проверить.
            Это может быть спор, возврат, несовпадение данных или попытка
            оплаты, исход которой долго не удаётся подтвердить. Это не
            обязательно запрос клиента на возврат. Сообщение само по себе не
            меняет VPN-доступ и не выполняет возврат. В режиме превью показан
            пример, а не реальный платёж или клиент.
          </AdminTooltip>
        </div>
        <div class="payment-cases-meta">
          <span v-if="cases.length" class="payment-cases-count">{{
            cases.length
          }}</span>
          <span v-if="previewMode" class="ad-payment-case-preview"
            >Тестовые данные</span
          >
        </div>
      </div>
      <button class="ad-button ad-secondary" :disabled="loading" @click="load">
        {{ loading ? 'Проверяем…' : 'Обновить сообщения' }}
      </button>
    </header>

    <p v-if="error" class="ad-payment-case-error" role="alert">
      {{ error }} Последний успешно загруженный список может быть устаревшим.
    </p>

    <div v-if="!cases.length && !error" class="payment-cases-empty">
      <strong>Нет сообщений, требующих проверки</strong>
      <span>Новые сигналы платёжного сервиса появятся здесь.</span>
    </div>
    <div v-else-if="!filteredCases.length" class="payment-cases-empty">
      <strong>Поиск ничего не нашёл</strong>
      <span>Попробуй другой статус, сумму или идентификатор.</span>
    </div>

    <div v-else class="payment-case-table-wrap">
      <table class="payment-case-table">
        <thead>
          <tr>
            <th scope="col">Сообщение</th>
            <th scope="col">Статус</th>
            <th scope="col">Сумма</th>
            <th scope="col">Данные</th>
          </tr>
        </thead>
        <tbody>
          <template v-for="item in filteredCases" :key="item.id">
            <tr v-for="event in item.events" :key="event.id">
              <td data-label="Сообщение" class="payment-case-message">
                <span class="payment-case-icon" aria-hidden="true">!</span>
                <span
                  ><strong>Требуется проверка</strong
                  ><small>Транзакция {{ shortID(item.id) }}</small></span
                >
              </td>
              <td data-label="Статус">
                <span class="payment-case-status">{{
                  statusLabel(event.status)
                }}</span><small class="payment-case-reason">{{
                  reasons[event.reason] ||
                  'Нужно проверить сведения от провайдера.'
                }}</small>
              </td>
              <td data-label="Сумма" class="payment-case-amount">
                {{ money(String(event.amount_minor)) }} ₽
              </td>
              <td data-label="Данные">
                <details class="payment-case-details">
                  <summary>
                    <span>Сведения о сообщении</span
                    ><AdminIcon
                      name="caret-down"
                      :size="17"
                      aria-hidden="true"
                    />
                  </summary>
                  <dl>
                    <div>
                      <dt>Пользователь</dt>
                      <dd>{{ event.user_id || 'Не сопоставлен' }}</dd>
                    </div>
                    <div>
                      <dt>Заказ</dt>
                      <dd>{{ event.order_id || 'Не сопоставлен' }}</dd>
                    </div>
                    <div>
                      <dt>ID сообщения</dt>
                      <dd>{{ event.id }}</dd>
                    </div>
                    <div>
                      <dt>Транзакция</dt>
                      <dd>{{ item.id }}</dd>
                    </div>
                    <div>
                      <dt>Ответственный</dt>
                      <dd>
                        {{
                          event.assigned_to === 'billing_support' ||
                          !event.assigned_to
                            ? 'Финансовая поддержка'
                            : event.assigned_to
                        }}
                      </dd>
                    </div>
                    <div>
                      <dt>Срок решения</dt>
                      <dd>
                        {{ dateLabel(event.due_at)
                        }}<strong v-if="event.overdue"> · Просрочено</strong>
                      </dd>
                    </div>
                    <div v-if="event.refund?.amount_minor != null">
                      <dt>Возврат</dt>
                      <dd>
                        {{ money(String(event.refund.amount_minor)) }} ₽ ·
                        {{ statusLabel(event.refund.status) }}
                      </dd>
                    </div>
                  </dl>
                </details>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>

    <button
      v-if="nextCursor"
      class="ad-button ad-secondary"
      :disabled="loading"
      @click="load(true)"
    >
      {{ loading ? 'Загружаем…' : 'Загрузить более ранние сообщения' }}
    </button>
  </section>
</template>

<script setup>
import { computed, ref, onMounted, onBeforeUnmount } from 'vue'
import api from '@/api'
import AdminTooltip from './shared/AdminTooltip.vue'
import AdminIcon from './shared/AdminIcon.vue'
import {
  paymentCaseNotices,
  paymentCasePage,
} from './paymentCaseNoticeModel.mjs'
import { minorMoney as money } from './ownerOperationsModel.mjs'

const props = defineProps({ query: { type: String, default: '' } })
const cases = ref([]),
  error = ref(''),
  loading = ref(false),
  nextCursor = ref(''),
  previewMode = ref(false)
let observations = []
const reasons = {
  provider_case_requires_review: 'Нужно решение администратора.',
  refund_confirmation_required: 'Нужно подтвердить факт возврата.',
  scope_or_amount_mismatch: 'Сумма или валюта не совпадает с заказом.',
  binding_unverified: 'Сообщение пока не удалось связать с заказом.',
  refund_status_mismatch: 'Статус возврата отличается от ответа провайдера.',
  payment_requires_refund_or_manual_resolution:
    'Подтверждённый платёж ожидает применения или возврата.',
  payment_attempt_requires_resolution:
    'Исход попытки оплаты не подтверждён за 24 часа. Счёт остаётся заблокирован до проверки.',
}
const filteredCases = computed(() => {
  const query = props.query.trim().toLocaleLowerCase()
  if (!query) return cases.value
  return cases.value.filter((item) => {
    const searchable = [
      item.id,
      ...item.events.flatMap((event) => [
        event.status,
        event.reason,
        event.user_id,
        event.order_id,
        event.id,
        event.amount_minor,
        reasons[event.reason],
      ]),
    ]
      .join(' ')
      .toLocaleLowerCase()
    return searchable.includes(query)
  })
})
function shortID(value) {
  return value ? `${value.slice(0, 8)}…` : '—'
}
function dateLabel(value) {
  const date = new Date(value)
  return Number.isFinite(date.getTime())
    ? date.toLocaleString('ru-RU', { dateStyle: 'short', timeStyle: 'short' })
    : 'Срок не задан'
}
function statusLabel(value) {
  return (
    {
      unknown: 'Статус не подтверждён',
      pending: 'Ожидает подтверждения',
      confirmed: 'Подтверждён',
      refunded: 'Возвращён',
      failed: 'Не выполнен',
      succeeded: 'Выполнен',
    }[value] || 'Нужна проверка статуса'
  )
}
let active = true,
  timer
async function load(older = false) {
  if (loading.value || !active) return
  loading.value = true
  try {
    const response = paymentCasePage(
      await api.get('/admin/payment-cases', {
        params: older ? { cursor: nextCursor.value } : {},
      }),
    )
    const combined = older
      ? [...observations, ...response.items]
      : response.items
    const data = paymentCaseNotices({ items: combined })
    if (active) {
      observations = combined
      cases.value = data
      nextCursor.value = response.next_cursor || ''
      previewMode.value = response.preview === true
      error.value = ''
      window.dispatchEvent(new Event('admin:operations-updated'))
    }
  } catch {
    if (active)
      error.value = 'Не удалось загрузить сообщения платёжного сервиса.'
  } finally {
    if (active) loading.value = false
  }
}
onMounted(() => {
  load()
  timer = setInterval(() => {
    if (document.visibilityState === 'visible') load()
  }, 30000)
})
onBeforeUnmount(() => {
  active = false
  clearInterval(timer)
})
</script>

<style scoped>
.payment-cases {
  display: grid;
  gap: 14px;
  padding: 18px;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-xl);
  background: var(--admin-kit-card);
  box-shadow: var(--admin-kit-shadow);
}
.payment-cases-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 14px;
  min-width: 0;
}
.payment-cases-title {
  display: grid;
  gap: 8px;
  min-width: 0;
}
.payment-cases-title-line {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
}
.payment-cases-title h2 {
  flex: 1 1 auto;
  min-width: 0;
  margin: 0;
  font-size: 18px;
  font-weight: 600;
  line-height: 1.3;
  letter-spacing: -0.015em;
}
.payment-cases-title-line :deep(.ad-tooltip-anchor) {
  flex: none;
  margin-top: 2px;
}
.payment-cases-meta {
  display: flex;
  align-items: center;
  gap: 7px;
}
.payment-cases-heading > .ad-button {
  flex: none;
  min-height: 40px;
}
.payment-cases-count {
  display: grid;
  place-items: center;
  min-width: 24px;
  height: 24px;
  padding: 0 6px;
  border-radius: 999px;
  background: var(--admin-kit-accent-bg);
  color: var(--admin-kit-accent);
  font-size: 12px;
  font-weight: 700;
}
.ad-payment-case-preview {
  padding: 4px 9px;
  border: 1px solid var(--admin-kit-line);
  border-radius: 999px;
  background: var(--admin-kit-raised);
  color: var(--admin-kit-muted);
  font-size: 11px;
  font-weight: 650;
}
.payment-cases-empty {
  display: grid;
  gap: 4px;
  padding: 16px;
  border: 1px dashed var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
}
.payment-cases-empty span {
  color: var(--admin-kit-muted);
  font-size: 13px;
}
.payment-case-table-wrap {
  width: 100%;
  min-width: 0;
  overflow-x: auto;
  border: 1px solid var(--admin-kit-line);
  border-radius: var(--admin-kit-radius-md);
  background: var(--admin-kit-raised);
  -webkit-overflow-scrolling: touch;
}
.payment-case-table {
  width: 100%;
  border-collapse: collapse;
  text-align: left;
}
.payment-case-table th {
  padding: 11px 13px;
  border-bottom: 1px solid var(--admin-kit-line);
  color: var(--admin-kit-muted);
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.035em;
  text-transform: uppercase;
}
.payment-case-table td {
  padding: 13px;
  border-bottom: 1px solid var(--admin-kit-line-soft);
  vertical-align: top;
}
.payment-case-table tbody tr:last-child td {
  border-bottom: 0;
}
.payment-case-message {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 195px;
}
.payment-case-icon {
  display: grid;
  place-items: center;
  width: 34px;
  height: 34px;
  flex: none;
  border: 1px solid color-mix(in srgb, #d1a06c 35%, var(--admin-kit-line));
  border-radius: 10px;
  background: color-mix(in srgb, #d1a06c 10%, var(--admin-kit-raised));
  color: #e0b47f;
  font-size: 18px;
  font-weight: 700;
}
.payment-case-message > span:last-child {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.payment-case-message strong {
  color: var(--admin-kit-text);
  font-size: 13px;
}
.payment-case-table td small {
  display: block;
  color: var(--admin-kit-muted);
  font-size: 11px;
  overflow-wrap: anywhere;
}
.payment-case-status {
  display: inline-flex;
  padding: 4px 8px;
  border: 1px solid var(--admin-kit-line);
  border-radius: 999px;
  background: var(--admin-kit-card);
  color: var(--admin-kit-text);
  font-size: 12px;
  line-height: 1.35;
}
.payment-case-reason {
  max-width: 190px;
  margin-top: 5px;
  line-height: 1.4;
}
.payment-case-amount {
  white-space: nowrap;
  font-weight: 650;
}
.payment-case-details {
  min-width: 160px;
  color: var(--admin-kit-muted);
  font-size: 12px;
}
.payment-case-details summary {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 32px;
  cursor: pointer;
  list-style: none;
}
.payment-case-details summary::-webkit-details-marker {
  display: none;
}
.payment-case-details summary::marker {
  content: '';
}
.payment-case-details summary :deep(svg) {
  flex: none;
  transition: transform 160ms ease;
}
.payment-case-details[open] summary :deep(svg) {
  transform: rotate(180deg);
}
.payment-case-details dl {
  display: grid;
  gap: 7px;
  margin: 8px 0 2px;
}
.payment-case-details dl > div {
  display: grid;
  gap: 2px;
}
.payment-case-details dt {
  color: var(--admin-kit-muted);
  font-size: 10px;
  text-transform: uppercase;
  letter-spacing: 0.035em;
}
.payment-case-details dd {
  margin: 0;
  color: var(--admin-kit-text);
  font-size: 12px;
  overflow-wrap: anywhere;
}
.ad-payment-case-error {
  margin: 0;
  color: var(--ad-danger, #ef9b9b);
}
@media (max-width: 600px) {
  .payment-cases {
    padding: 15px;
  }
  .payment-cases-heading {
    display: grid;
  }
  .payment-cases-heading > .ad-button {
    width: 100%;
  }
  .payment-cases-title h2 {
    font-size: 17px;
  }
  .payment-case-table-wrap {
    overflow: visible;
    border: 0;
    background: transparent;
  }
  .payment-case-table,
  .payment-case-table tbody {
    display: grid;
    gap: 9px;
  }
  .payment-case-table thead {
    position: absolute;
    width: 1px;
    height: 1px;
    padding: 0;
    margin: -1px;
    overflow: hidden;
    clip: rect(0, 0, 0, 0);
    white-space: nowrap;
    border: 0;
  }
  .payment-case-table tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 0 12px;
    padding: 12px;
    border: 1px solid var(--admin-kit-line);
    border-radius: var(--admin-kit-radius-md);
    background: var(--admin-kit-raised);
  }
  .payment-case-table td {
    display: grid;
    gap: 5px;
    min-width: 0;
    padding: 8px 0;
    border: 0;
  }
  .payment-case-table td::before {
    content: attr(data-label);
    color: var(--admin-kit-muted);
    font-size: 10px;
    font-weight: 650;
    letter-spacing: 0.035em;
    text-transform: uppercase;
  }
  .payment-case-table td.payment-case-message {
    grid-column: 1/-1;
    display: flex;
    min-width: 0;
    padding-top: 0;
  }
  .payment-case-table td.payment-case-message::before {
    display: none;
  }
  .payment-case-table td[data-label='Статус'] {
    grid-column: 1;
  }
  .payment-case-table td[data-label='Сумма'] {
    grid-column: 2;
    justify-items: end;
    white-space: nowrap;
  }
  .payment-case-table td[data-label='Данные'] {
    grid-column: 1/-1;
    border-top: 1px solid var(--admin-kit-line-soft);
    margin-top: 3px;
    padding-bottom: 0;
  }
  .payment-case-reason {
    max-width: none;
  }
  .payment-case-details {
    width: 100%;
  }
}
</style>
