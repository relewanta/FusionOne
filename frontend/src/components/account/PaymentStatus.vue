<template>
  <Transition name="checkout" :css="showSummary">
    <section
      v-if="order && showSummary"
      class="checkout-status"
      :class="{ 'is-web': !mini }"
      aria-label="Статус оплаты"
    >
      <button
        class="checkout-summary"
        type="button"
        aria-haspopup="dialog"
        :aria-expanded="detailsOpen"
        @click="detailsOpen = true"
      >
        <span class="checkout-icon" :class="tone"
          ><AppIcon
            :name="statusIcon"
            :size="18"
            :class="{ 'checkout-spin': processing }"
        /></span>
        <span class="checkout-copy"
          ><strong aria-live="polite">{{ compactTitle }}</strong
          ><small>{{ order.label }}</small></span
        >
      </button>
      <button
        v-if="done"
        class="checkout-dismiss"
        type="button"
        aria-label="Скрыть уведомление о платеже"
        @click="clear"
      >
        <AppIcon name="x" :size="16" />
      </button>
    </section>
  </Transition>
  <BottomSheet
    :model-value="detailsOpen && Boolean(order)"
    :dismissible="!busy"
    :title="title"
    :subtitle="displayOrder?.label || ''"
    @update:model-value="setDetailsOpen"
    @closed="closed"
  >
    <div v-if="displayOrder" class="payment-detail">
      <p class="payment-description">{{ description }}</p>
      <p v-if="error" role="alert" class="payment-error">{{ error }}</p>
      <div class="payment-actions">
        <button
          v-if="status === 'fulfilled' && connectNext"
          type="button"
          class="payment-primary"
          @click="nextAction"
        >
          Подключить устройство
        </button>
        <button
          v-if="canResume"
          type="button"
          class="payment-primary"
          @click="resume"
        >
          {{ resumePaymentLabel }}
        </button>
        <button
          v-if="!done"
          type="button"
          :class="canResume ? 'payment-secondary' : 'payment-primary'"
          :disabled="checking"
          @click="check"
        >
          <AppIcon
            v-if="checking"
            name="spinner"
            :size="17"
            class="checkout-spin"
          />{{ checking ? 'Проверяем…' : 'Проверить оплату' }}
        </button>
        <button
          v-if="safeSupportOrderID(displayOrder?.id)"
          type="button"
          class="payment-secondary"
          @click="contactSupport"
        >
          Помощь с заказом
        </button>
        <button
          v-if="done"
          type="button"
          :class="
            connectNext && status === 'fulfilled'
              ? 'payment-secondary'
              : 'payment-primary'
          "
          @click="clear"
        >
          Готово
        </button>
      </div>
    </div>
  </BottomSheet>
</template>
<script setup>
import { ref, computed, watch, onMounted, onUnmounted } from 'vue'
import { useCheckout } from '@/composables/useCheckout'
import { useRouter } from 'vue-router'
import BottomSheet from '@/miniapp/components/BottomSheet.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { money } from '@/shared/lib/format'
import { safeSupportOrderID } from '@/utils/supportOrder.js'
const router = useRouter()
const mini = router.options.history.base.startsWith('/app')
const props = defineProps({
  userId: { type: String, default: '' },
  showSummary: { type: Boolean, default: true },
})
const emit = defineEmits(['fulfilled'])
const {
  order,
  error,
  checking,
  busy,
  detailsOpen,
  bind,
  check,
  resume,
  clear,
} = useCheckout()
// Preserve the content during the closing animation, but never across accounts.
const retainedOrder = ref(null)
const displayOrder = computed(() => order.value || retainedOrder.value)
function contactSupport() {
  const orderID = safeSupportOrderID(displayOrder.value?.id)
  if (!orderID) return
  detailsOpen.value = false
  window.dispatchEvent(
    new CustomEvent('fusion:open-support', { detail: { orderID } }),
  )
}
const status = computed(() => displayOrder.value?.status)
const done = computed(() =>
  ['fulfilled', 'failed', 'expired', 'cancelled', 'canceled'].includes(
    status.value,
  ),
)
const failed = computed(() =>
  ['failed', 'expired', 'cancelled', 'canceled'].includes(status.value),
)
const processing = computed(() =>
  ['paid', 'provisioning'].includes(status.value),
)
const canResume = computed(
  () => ['pending', 'unknown'].includes(status.value) && !error.value,
)
const connectNext = computed(
  () =>
    displayOrder.value?.kind === 'device' ||
    (displayOrder.value?.kind === 'subscription' &&
      !displayOrder.value?.renewal),
)
const title = computed(
  () =>
    ({
      pending: 'Ожидаем оплату',
      expired: 'Срок счёта истёк',
      paid: 'Оплата получена',
      provisioning: 'Активируем покупку',
      fulfilled: 'Покупка активна',
      failed: 'Не удалось завершить покупку',
      cancelled: 'Платёж отменён',
      canceled: 'Платёж отменён',
    })[status.value] || 'Проверяем оплату',
)
const compactTitle = computed(() => {
  if (error.value && !done.value) return 'Статус оплаты недоступен'
  if (status.value === 'fulfilled') {
    if (displayOrder.value.kind === 'bypass') return 'Трафик добавлен'
    if (displayOrder.value.kind === 'device')
      return 'Место для устройства добавлено'
    return displayOrder.value.renewal
      ? 'Подписка продлена'
      : 'Подписка подключена'
  }
  if (processing.value) return 'Оплата получена · активируем'
  return status.value === 'pending' ? 'Ожидает оплаты' : title.value
})
const tone = computed(() =>
  status.value === 'fulfilled'
    ? 'is-success'
    : error.value || failed.value
      ? 'is-warning'
      : '',
)
const statusIcon = computed(() =>
  status.value === 'fulfilled'
    ? 'check'
    : error.value || failed.value
      ? 'help'
      : processing.value
        ? 'spinner'
        : 'credit-card',
)
const description = computed(() => {
  if (status.value === 'fulfilled') {
    if (displayOrder.value.kind === 'bypass')
      return 'Трафик начислен. Обновите подписку в VPN-приложении, если серверы «Обход» ещё не появились.'
    if (displayOrder.value.kind === 'device')
      return 'Место добавлено. Теперь можно подключить ещё одно устройство.'
    return displayOrder.value.renewal
      ? 'Подписка продлена. Настройки в VPN-приложении менять не нужно.'
      : 'Доступ готов. Подключите устройство по инструкции.'
  }
  if (processing.value)
    return 'Оплата подтверждена. Подготавливаем доступ — статус обновится автоматически.'
  if (failed.value)
    return 'Если деньги списались, напишите в поддержку и приложите квитанцию.'
  return 'После оплаты статус обновится автоматически. Если уже оплатили, повторно платить не нужно.'
})
function nextAction() {
  clear()
  router.push(
    mini ? '/setup' : { path: '/dashboard', query: { section: 'connect' } },
  )
}
function paymentLabel(label, amount) {
  return (
    'Оплатить ' +
    label +
    (Number.isFinite(amount) ? ' — ' + money(amount) + ' ₽' : '')
  )
}
const resumePaymentLabel = computed(() =>
  paymentLabel(
    displayOrder.value?.paymentLabel || displayOrder.value?.label || 'покупку',
    displayOrder.value?.amount,
  ),
)
function setDetailsOpen(value) {
  if (!value && busy.value) return
  detailsOpen.value = value
}
function closed() {
  if (!order.value) retainedOrder.value = null
}
watch(
  () => props.userId,
  (id) => {
    retainedOrder.value = null
    bind(id)
    check()
  },
  { immediate: true },
)
watch(
  order,
  (value) => {
    if (value) retainedOrder.value = value
  },
  { immediate: true, flush: 'sync' },
)
watch(
  () => order.value?.id,
  (id) => {
    if (id) check()
  },
)
watch(
  () => order.value?.status,
  (value, old) => {
    if (value === 'fulfilled' && old !== value) emit('fulfilled')
  },
)
let timer
function visible() {
  if (document.visibilityState === 'visible' && order.value && !done.value)
    check()
}
onMounted(() => {
  timer = setInterval(visible, 5000)
  document.addEventListener('visibilitychange', visible)
  window.addEventListener('focus', visible)
  window.addEventListener('pageshow', visible)
})
onUnmounted(() => {
  clearInterval(timer)
  document.removeEventListener('visibilitychange', visible)
  window.removeEventListener('focus', visible)
  window.removeEventListener('pageshow', visible)
})
</script>
<style scoped>
.checkout-status {
  display: flex;
  align-items: center;
  gap: 4px;
  max-width: 552px;
  width: calc(100% - 48px);
  margin: 12px auto 18px;
  border: 1px solid var(--m-line-strong, #ffffff1c);
  border-radius: 15px;
  background: var(--m-highlight, #ffffff04);
  color: var(--m-text, #f3f5fc);
}
.checkout-status.is-web {
  width: 100%;
  max-width: none;
  margin: 0 0 24px;
}
.checkout-summary {
  display: flex;
  align-items: center;
  gap: 11px;
  flex: 1;
  min-width: 0;
  padding: 13px 14px;
  text-align: left;
  border-radius: 14px;
}
.checkout-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 34px;
  height: 34px;
  background: #9cc8ff0d;
  border-radius: 11px;
  color: var(--m-link, #bdd6ef);
}
.checkout-icon.is-success {
  color: #a5d4bc;
  background: #8bcda10b;
}
.checkout-icon.is-warning {
  color: #d4bb96;
  background: #d4bb960a;
}
.checkout-copy {
  display: grid;
  gap: 4px;
  min-width: 0;
  flex: 1;
}
.checkout-copy strong {
  font-size: 13px;
  font-weight: 550;
  line-height: 1.4;
  overflow-wrap: anywhere;
}
.checkout-copy small {
  font-size: 11px;
  line-height: 1.4;
  color: var(--m-muted, #a4b1c5);
  overflow-wrap: anywhere;
}
.checkout-chevron {
  color: var(--m-muted, #a4b1c5);
  flex: none;
}
.checkout-dismiss {
  display: grid;
  place-items: center;
  flex: none;
  min-width: 40px;
  min-height: 44px;
  margin-right: 4px;
  color: var(--m-muted, #a4b1c5);
  border-radius: 50%;
}
.checkout-summary:focus-visible,
.checkout-dismiss:focus-visible,
.payment-text:focus-visible {
  outline: 2px solid var(--m-link, #bdd6ef);
  outline-offset: 2px;
}
.payment-detail {
  color: var(--m-text, #f3f5fc);
}
.payment-description {
  font-size: 14px;
  line-height: 1.7;
  color: var(--m-muted, #a4b1c5);
}
.payment-error {
  font-size: 13px;
  line-height: 1.65;
  padding: 13px;
  margin-top: 15px;
  border: 1px solid #d4a48030;
  border-radius: 12px;
  color: #d8c2aa;
}
.payment-actions {
  display: grid;
  gap: 10px;
  margin-top: 24px;
}
.payment-primary,
.payment-secondary {
  display: flex;
  align-items: center;
  justify-content: center;
  gap: 9px;
  min-height: 48px;
  padding: 12px 17px;
  border-radius: 100px;
  font-size: 14px;
  font-weight: 600;
  line-height: 1.4;
}
.payment-primary {
  background: var(--m-action-surface, #e8f3ff);
  color: var(--m-action-ink, #183148);
}
.payment-secondary {
  border: 1px solid var(--m-line-strong, #ffffff20);
  background: var(--m-highlight, #ffffff05);
  color: var(--m-text, #f3f5fc);
}
.payment-primary:disabled,
.payment-secondary:disabled {
  opacity: 0.6;
  cursor: wait;
}
.payment-primary:focus-visible,
.payment-secondary:focus-visible {
  outline: 2px solid var(--m-link, #bdd6ef);
  outline-offset: 3px;
}
.payment-text {
  display: block;
  min-height: 44px;
  margin: 9px auto 0;
  padding: 10px;
  font-size: 12px;
  line-height: 1.5;
  color: var(--m-muted, #a4b1c5);
  text-align: center;
}
.checkout-spin {
  animation: checkout-spin 1.2s linear infinite;
}
@keyframes checkout-spin {
  to {
    transform: rotate(360deg);
  }
}
.checkout-enter-active,
.checkout-leave-active {
  transition:
    opacity 0.2s ease,
    transform 0.2s var(--m-ease, ease);
}
.checkout-enter-from,
.checkout-leave-to {
  opacity: 0;
  transform: translateY(4px);
}
@media (max-width: 350px) {
  .checkout-status {
    width: calc(100% - 36px);
  }
  .checkout-summary {
    padding: 12px;
    gap: 9px;
  }
  .checkout-copy strong {
    font-size: 12px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .checkout-enter-active,
  .checkout-leave-active {
    transition: none;
  }
  .checkout-spin {
    animation: none;
  }
}
</style>
