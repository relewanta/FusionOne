<template>
  <component
    :is="embedded ? 'section' : AdminPage"
    title="Операции и обслуживание"
    eyebrow="СИСТЕМА"
    description="Незавершённая работа и действия, которым требуется внимание администратора."
  >
    <R1OwnerOperations
      v-if="data?.schema_version === 1"
      :data="ownerData"
      :loading="loading"
      :error="error"
      :allowed-sections="
        sectionOnly === 'maintenance'
          ? ['maintenance', 'issues']
          : sectionOnly === 'sales'
            ? ['sales']
            : sectionOnly
              ? [sectionOnly, 'maintenance']
              : null
      "
      :visible-sections="
        sectionOnly === 'maintenance' && route.query.ops === 'issues'
          ? ['issues']
          : sectionOnly
            ? [sectionOnly]
            : null
      "
      :compact="['payments', 'sales'].includes(sectionOnly)"
      :title="
        sectionOnly === 'payments'
          ? 'Платежи'
          : sectionOnly === 'sales'
            ? 'Доступность продаж'
            : undefined
      "
      :payment-search-query="paymentSearchQuery"
      @reload="load"
    />
    <section v-else-if="ownerRefundOnly" class="ad-card ad-stack" role="alert">
      <p>{{ error || 'TEST-действия владельца пока недоступны' }}</p>
      <button class="ad-button" :disabled="loading" @click="load">
        Повторить загрузку
      </button>
    </section>
    <AdminState
      v-else-if="sectionOnly === 'sales' && data"
      error
      title="Не удалось отобразить управление продажами"
      description="Ответ API /admin/operations не соответствует контракту schema_version: 1. Обновите страницу; если ошибка повторится, передайте владельцу ответ API без cookie и токенов."
      retry
      @retry="load"
    />
    <section v-else class="ad-stack" aria-label="Состояние операций">
      <div v-if="loading && !data" role="status">Загружаем состояние…</div>
      <AdminState
        v-else-if="error && !data"
        error
        title="Не удалось загрузить состояние"
        :description="error"
        retry
        @retry="load"
      />
      <template v-else-if="data">
        <div class="operations-heading">
          <h2>Незавершённая работа</h2>
          <button
            class="ad-button ad-secondary"
            :disabled="loading"
            @click="load"
          >
            {{ loading ? 'Обновляем…' : 'Обновить' }}
          </button>
        </div>
        <p v-if="error" role="alert">
          {{ error }} Показаны последние успешно загруженные данные.
        </p>
        <dl class="operations-counts">
          <div v-for="(label, key) in labels" :key="key">
            <dt>{{ label }}</dt>
            <dd>{{ data[key] ?? '—' }}</dd>
          </div>
        </dl>
        <p class="ad-caption">
          Счётчики показывают незавершённые операции, а не число ошибок.
        </p>
        <section
          v-if="data.unknown_checkouts"
          class="operations-warning"
          aria-labelledby="unknown-title"
        >
          <h3 id="unknown-title">Счета требуют сверки</h3>
          <p>
            Сначала проверьте результат у платёжного провайдера. Не создавайте
            повторный счёт, пока исход операции неизвестен.
          </p>
          <details v-if="data.unknown_attempts?.length">
            <summary>
              Технические сведения ({{ data.unknown_attempts.length }})
            </summary>
            <ul>
              <li v-for="attempt in data.unknown_attempts" :key="attempt.id">
                <strong
                  >{{ attempt.amount }} ₽ ·
                  {{ attempt.provider || 'Платёжный провайдер' }}</strong
                >
                <small
                  >Счёт {{ attempt.id }} · пользователь
                  {{ attempt.user_id }}</small
                >
              </li>
            </ul>
          </details>
        </section>
        <section
          v-if="data.orders?.length"
          class="operations-orders"
          aria-labelledby="activation-title"
        >
          <h3 id="activation-title">Оплаченные заказы, ожидающие выдачи</h3>
          <ul>
            <li v-for="order in data.orders" :key="order.id">
              <div>
                <strong
                  >{{ order.amount }} ₽ ·
                  {{ orderStatus(order.status) }}</strong
                >
                <details>
                  <summary>Номер заказа</summary>
                  <code>{{ order.id }}</code>
                </details>
              </div>
              <button
                class="ad-button ad-secondary"
                :disabled="busy === order.id"
                @click="retry(order.id)"
              >
                {{ busy === order.id ? 'Проверяем…' : 'Повторить выдачу' }}
              </button>
            </li>
          </ul>
        </section>
        <p v-if="!metricsComplete" class="operations-warning" role="status">
          Часть показателей не загружена. Полное отсутствие незавершённых
          операций не подтверждено.
        </p>
        <p v-else-if="!hasPendingWork" class="operations-clear" role="status">
          Незавершённых операций нет.
        </p>
      </template>
    </section>
  </component>
</template>
<script setup>
import { ref, onMounted, computed } from 'vue'
import { useRoute } from 'vue-router'
import api from '@/api'
import AdminPage from './shared/AdminPage.vue'
import AdminState from './shared/AdminState.vue'
import R1OwnerOperations from './R1OwnerOperations.vue'
import { t072RefundActions } from './ownerOperationsModel.mjs'
const props = defineProps({
  ownerRefundOnly: { type: Boolean, default: false },
  embedded: { type: Boolean, default: false },
  sectionOnly: { type: String, default: '' },
  paymentSearchQuery: { type: String, default: undefined },
})
const data = ref(null),
  loading = ref(false),
  error = ref(''),
  busy = ref('')
const ownerData = computed(() =>
  props.ownerRefundOnly && data.value?.schema_version === 1
    ? { ...data.value, actions: t072RefundActions(data.value.actions) }
    : data.value,
)
const route = useRoute()
const labels = {
  pending_activations: 'Оплаченные заказы в работе',
  pending_vpn_sync: 'Обновления VPN',
  pending_notifications: 'Уведомления о покупках',
  pending_support_notifications: 'Ответы поддержки к доставке',
  unknown_checkouts: 'Счета, требующие сверки',
}
const metricsComplete = computed(
  () =>
    Boolean(data.value) &&
    Object.keys(labels).every((key) => Number.isFinite(data.value[key])),
)
const hasPendingWork = computed(
  () =>
    Object.keys(labels).some((key) => Number(data.value?.[key]) > 0) ||
    Boolean(data.value?.orders?.length || data.value?.unknown_attempts?.length),
)
function orderStatus(status) {
  return (
    {
      paid: 'Оплачен · ожидает выдачи',
      access_pending: 'Выдача проверяется',
      fulfilled: 'Выдан',
      unknown: 'Результат уточняется',
      pending: 'Ожидает оплаты',
      failed: 'Не завершён',
    }[status] || 'Статус требует проверки'
  )
}
async function load(owner) {
  if (loading.value) return
  loading.value = true
  try {
    data.value = (
      await api.get('/admin/operations', {
        params:
          typeof owner === 'string' && !props.sectionOnly
            ? { user_id: owner }
            : undefined,
      })
    ).data
    error.value = ''
    window.dispatchEvent(new Event('admin:operations-updated'))
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}
function prefillOwner() {
  const selected = route.query.user_id
  if (
    typeof selected === 'string' &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(
      selected,
    )
  )
    return selected
  const user = route.query.t072_user
  return route.query.t072_refund === '1' &&
    typeof user === 'string' &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(user)
    ? user
    : undefined
}
async function retry(id) {
  busy.value = id
  try {
    await api.post('/admin/operations', { transaction_id: id })
    await load()
  } catch (e) {
    error.value = e.message
  } finally {
    busy.value = ''
  }
}
onMounted(() => load(prefillOwner()))
</script>
<style scoped>
.operations-heading {
  display: flex;
  gap: 12px;
  justify-content: space-between;
  align-items: center;
}
.operations-counts {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(160px, 1fr));
  gap: 12px;
}
.operations-counts div {
  padding: 12px;
  background: #ffffff05;
  border: 1px solid #ffffff12;
  border-radius: 12px;
}
.operations-counts dd {
  font-size: 24px;
  font-weight: 600;
  margin: 6px 0 0;
}
.operations-counts dt {
  font-size: 13px;
  color: var(--ad-muted, #b8c3d0);
}
li {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  justify-content: space-between;
  padding: 14px 0;
  border-bottom: 1px solid #ffffff12;
}
small {
  display: block;
  overflow-wrap: anywhere;
}
.operations-warning {
  padding: 16px;
  border: 1px solid #e7c87a44;
  border-radius: 12px;
  background: #e7c87a0c;
}
.operations-warning h3,
.operations-orders h3 {
  margin: 0 0 8px;
  font-size: 15px;
}
.operations-warning p {
  margin: 0 0 10px;
}
.operations-clear {
  padding: 14px 0;
  color: var(--ad-muted);
}
</style>
