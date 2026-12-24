<template>
  <section class="account-tools" aria-label="Платежи и безопасность">
    <AnimatedDisclosure
      v-if="r1"
      v-model="orderHistoryExpanded"
      card
      icon="receipt"
      title="История покупок"
      subtitle="Счета, покупки и их статусы"
    >
      <div class="tools-body">
        <p v-if="ordersLoading" role="status">Загружаем покупки…</p>
        <p v-else-if="ordersError" role="alert">
          {{ ordersError }} <button @click="loadOrders">Повторить</button>
        </p>
        <p v-else-if="!orders.length">Покупок пока нет.</p>
        <ol v-else>
          <li v-for="order in orders" :key="order.id" class="purchase-order">
            <div class="payment-line">
              <strong>{{ order.label || orderKindLabel(order) }}</strong>
              <span class="payment-status">{{ orderStatusLabel(order) }}</span>
            </div>
            <p class="payment-description">
              <span>{{ dateTime(order.created_at) }}</span>
              <span class="payment-amount">{{
                minorMoney(order.amount_minor)
              }}</span>
            </p>
          </li>
        </ol>
      </div>
    </AnimatedDisclosure>
    <AnimatedDisclosure
      v-if="!r1"
      v-model="historyExpanded"
      card
      icon="credit-card"
      title="История платежей"
      subtitle="Счета, оплаты и их статус"
    >
      <div class="tools-body">
        <p v-if="loading" role="status">Загружаем платежи…</p>
        <p v-else-if="historyError" role="alert">
          {{ historyError }} <button @click="loadHistory">Повторить</button>
        </p>
        <p v-else-if="!payments.length">Платежей пока нет.</p>
        <ol v-else>
          <li v-for="p in payments" :key="p.id" class="payment-item">
            <div class="payment-line">
              <strong class="payment-date">{{
                new Date(p.created_at).toLocaleDateString('ru-RU', {
                  day: 'numeric',
                  month: 'long',
                  year: 'numeric',
                })
              }}</strong>
              <span class="payment-status" :class="`is-${p.status}`">{{
                status(p.status)
              }}</span>
            </div>
            <p class="payment-description">
              <span>
                {{
                  p.target === 'buy_device'
                    ? 'Устройство'
                    : p.target.startsWith('bypass:')
                      ? 'Обходной трафик'
                      : 'Подписка'
                }}
              </span>
              <span class="payment-amount">{{ money(p.amount) }} ₽</span>
            </p>
            <small class="payment-id">Номер для поддержки: {{ p.id }}</small
            ><a
              v-if="p.status === 'pending' && p.pay_url"
              class="payment-open-invoice"
              :href="p.pay_url"
              target="_blank"
              rel="noopener noreferrer"
              @click="openPaymentLink($event, p.pay_url)"
              >Открыть счёт</a
            >
          </li>
        </ol>
        <p v-if="payments.length === 50">
          Показаны последние 50 платежей. Более раннюю историю можно запросить у
          поддержки.
        </p>
      </div>
    </AnimatedDisclosure>
    <AnimatedDisclosure
      card
      icon="shield-check"
      title="Безопасность ссылки"
      subtitle="Замена ссылки при потере или утечке"
    >
      <div class="tools-body">
        <p>
          Ссылка даёт доступ к вашей подписке. Передавайте её только на свои
          устройства.
        </p>
        <p>
          После замены старая объединённая ссылка перестанет обновляться. Новую
          нужно добавить во все ваши VPN-приложения. Уже загруженные настройки
          подключения этим действием не отзываются; при утечке доступа
          обратитесь в поддержку.
        </p>
        <label class="tools-confirm"
          ><input v-model="confirmed" type="checkbox" /><span
            >Я готов заново добавить подписку на своих устройствах</span
          ></label
        ><button
          class="tools-rotate"
          :disabled="!confirmed || rotating"
          @click="rotate"
        >
          {{ rotating ? 'Меняем ссылку…' : 'Заменить ссылку подписки' }}
        </button>
        <p v-if="rotationMessage" role="status">{{ rotationMessage }}</p>
      </div>
    </AnimatedDisclosure>
  </section>
</template>
<script setup>
import { ref, watch } from 'vue'
import { userApi } from '@/api'
import AnimatedDisclosure from '@/miniapp/components/AnimatedDisclosure.vue'
import { openExternal } from '@/miniapp/composables/useTelegram'
import {
  minorMoney,
  orderStatusLabel,
} from '@/features/billing/model/r1Checkout'
import { formatDateTime } from '@/shared/lib/format'
const props = defineProps({
  userId: { type: String, default: '' },
  r1: Boolean,
})
const historyExpanded = ref(false)
const orderHistoryExpanded = ref(false)
let historyGeneration = 0
let orderGeneration = 0
watch(
  () => props.userId,
  () => {
    historyGeneration++
    payments.value = []
    loaded.value = false
    historyError.value = ''
    loading.value = false
    orderGeneration++
    orders.value = []
    ordersLoaded.value = false
    ordersError.value = ''
    ordersLoading.value = false
    orderHistoryExpanded.value = false
    confirmed.value = false
    rotationMessage.value = ''
    historyExpanded.value = false
  },
)
const emit = defineEmits(['changed'])

function openPaymentLink(event, url) {
  if (!window.Telegram?.WebApp?.openLink || !url) return
  event.preventDefault()
  openExternal(url)
}
const loading = ref(false),
  historyError = ref(''),
  payments = ref([]),
  loaded = ref(false),
  confirmed = ref(false),
  rotating = ref(false),
  rotationMessage = ref('')
const orders = ref([]),
  ordersLoaded = ref(false),
  ordersLoading = ref(false),
  ordersError = ref('')
const dateTime = formatDateTime
function orderKindLabel(order) {
  return (
    {
      ordinary_period: 'Подписка',
      device_extension: 'Дополнительное место',
      bypass_pack: 'Обходной трафик',
    }[order?.kind] || 'Покупка'
  )
}
async function loadOrders() {
  if (ordersLoading.value) return
  const generation = ++orderGeneration
  const owner = props.userId
  ordersLoading.value = true
  ordersError.value = ''
  try {
    const { data } = await userApi.getOrders()
    if (generation !== orderGeneration || owner !== props.userId) return
    if (!Array.isArray(data)) throw new Error('Не удалось загрузить покупки')
    orders.value = data
    ordersLoaded.value = true
  } catch (e) {
    if (generation === orderGeneration && owner === props.userId)
      ordersError.value = e.message
  } finally {
    if (generation === orderGeneration) ordersLoading.value = false
  }
}
watch(orderHistoryExpanded, (open) => {
  if (open && !ordersLoaded.value) loadOrders()
})
const money = (v) =>
  new Intl.NumberFormat('ru-RU', { maximumFractionDigits: 2 }).format(Number(v))
const status = (v) =>
  ({
    pending: 'Ожидает оплаты',
    paid: 'Оплачен · ожидает активации',
    provisioning: 'Оплачен · активируем',
    fulfilled: 'Оплачен · активирован',
    failed: 'Не завершён',
    expired: 'Срок счёта истёк',
  })[v] || 'Проверяется'
async function loadHistory() {
  if (loading.value) return
  const generation = ++historyGeneration
  const owner = props.userId
  loading.value = true
  historyError.value = ''
  try {
    const { data } = await userApi.getPayments()
    if (generation !== historyGeneration || owner !== props.userId) return
    if (!Array.isArray(data))
      throw new Error('Сервер вернул неверную историю платежей')
    payments.value = data
    loaded.value = true
  } catch (e) {
    if (generation === historyGeneration && owner === props.userId)
      historyError.value = e.message
  } finally {
    if (generation === historyGeneration) loading.value = false
  }
}
watch(historyExpanded, (open) => {
  if (open && !loaded.value) loadHistory()
})
async function rotate() {
  if (!confirmed.value || rotating.value) return
  rotating.value = true
  rotationMessage.value = ''
  try {
    await userApi.rotateSubscription()
    confirmed.value = false
    rotationMessage.value =
      'Ссылка заменена. Добавьте подписку заново через раздел подключения.'
    emit('changed')
  } catch (e) {
    rotationMessage.value = e.message
  } finally {
    rotating.value = false
  }
}
</script>
<style scoped>
.account-tools {
  color: inherit;
  display: grid;
  gap: 12px;
}
.tools-body {
  padding: 0;
  line-height: 1.6;
  font-size: 14px;
}
.tools-body p {
  margin: 8px 0;
  color: var(--m-muted, #b8c3d0);
}
label {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  margin: 14px 0;
}
input {
  margin-top: 5px;
  flex: none;
}
button {
  min-height: 44px;
  padding: 10px 16px;
  border-radius: 12px;
  border: 1px solid #ffffff25;
  background: #ffffff12;
  color: inherit;
}
button:disabled {
  opacity: 0.45;
}
button:focus-visible,
summary:focus-visible {
  outline: 2px solid #9bc7e9;
  outline-offset: 3px;
}
ol {
  list-style: none;
  padding: 0;
}
li {
  padding: 14px 0;
  border-bottom: 1px solid #ffffff14;
}
small {
  overflow-wrap: anywhere;
  color: var(--m-muted, #b8c3d0);
}
.payment-line {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
</style>
<style scoped>
.account-tools,
.account-tools details,
.tools-body {
  min-width: 0;
  max-width: 100%;
}
.tools-body .tools-confirm {
  display: grid;
  grid-template-columns: 20px minmax(0, 1fr);
  align-items: start;
  gap: 12px;
  min-height: 44px;
  margin: 16px 0;
  cursor: pointer;
}
.tools-confirm input[type='checkbox'] {
  appearance: auto;
  width: 20px;
  min-width: 20px;
  max-width: 20px;
  height: 20px;
  min-height: 20px;
  padding: 0;
  margin: 3px 0 0;
  accent-color: var(--m-link, #9bc7e9);
  border-radius: 4px;
}
.tools-confirm span {
  min-width: 0;
  overflow-wrap: anywhere;
  line-height: 1.6;
}
.tools-body button {
  max-width: 100%;
  white-space: normal;
  overflow-wrap: anywhere;
}
.tools-body ol {
  display: grid;
  gap: 0;
  margin: 4px 0 8px;
  border: 0;
  border-radius: 0;
  background: transparent;
}
.tools-body .payment-item,
.tools-body .purchase-order {
  padding: 16px 2px;
  border-bottom: 1px solid var(--m-line, #dfe1e3);
  background: transparent;
}
.tools-body .payment-item:last-child,
.tools-body .purchase-order:last-child {
  border-bottom: 0;
}
.payment-line strong {
  color: var(--m-text, #17191d);
  font-size: 17px;
  font-weight: 850;
}
.payment-date {
  letter-spacing: -0.025em;
}
.payment-status {
  padding: 5px 9px;
  border: 1px solid var(--m-line, #dfe1e3);
  border-radius: 999px;
  color: var(--m-muted, #555b65);
  background: var(--m-surface-2, #f1f2f3);
  font-size: 11px;
  font-weight: 750;
  line-height: 1.25;
}
.payment-status.is-fulfilled {
  border-color: #bed35e;
  color: #33410d;
  background: #e6f1b8;
}
.payment-status.is-pending {
  border-color: #e1c78c;
  color: #674a15;
  background: #fff2d4;
}
.payment-status.is-failed,
.payment-status.is-expired {
  border-color: #e5b6b6;
  color: #762d2d;
  background: #ffeded;
}
.payment-description {
  margin: 8px 0 4px !important;
  display: flex;
  align-items: baseline;
  flex-wrap: wrap;
  gap: 5px 9px;
  color: var(--m-muted, #555b65) !important;
  font-size: 13px;
}
.payment-amount {
  color: var(--m-muted, #555b65);
  font-size: 12px;
  font-weight: 650;
}
.payment-id {
  display: block;
  font-size: 11px;
  line-height: 1.5;
}
.tools-body .payment-open-invoice {
  display: inline-flex;
  min-height: 36px;
  align-items: center;
  margin-top: 8px;
  padding: 0 12px;
  border: 1px solid var(--m-line-strong, #c7cbd1);
  border-radius: 999px;
  color: var(--m-text, #17191d);
  background: var(--m-surface-2, #f1f2f3);
  font-size: 12px;
  font-weight: 750;
  text-decoration: none;
}
.tools-body .tools-rotate {
  display: flex;
  width: 100%;
  min-height: 50px;
  align-items: center;
  justify-content: center;
  margin-top: 8px;
  border: 2px solid #17191c;
  border-radius: 999px;
  color: #17191c;
  background: #c5dc63;
  box-shadow: 0 3px 0 #17191c;
  font-weight: 850;
}
.tools-body .tools-rotate:disabled {
  opacity: 0.58;
}
@media (prefers-reduced-motion: no-preference) {
  .tools-body .tools-rotate,
  .tools-body .payment-open-invoice {
    transition:
      transform 150ms ease,
      box-shadow 150ms ease,
      background-color 150ms ease;
  }
  .tools-body .tools-rotate:hover:not(:disabled) {
    background: #d1e77b;
    transform: translateY(-1px);
  }
}
</style>
