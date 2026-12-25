<template>
  <div class="payment-status">
    <p v-if="order.purchased.duration_days">
      {{ subscriptionPeriod(order.purchased.duration_days) }} ·
      {{ minorMoney(order.amount_minor) }}
    </p>
    <ol aria-label="Статус подписки" aria-live="polite">
      <li
        v-for="(label, index) in steps"
        :key="label"
        :aria-current="index + 1 === step ? 'step' : undefined"
      >
        <AppIcon
          :name="index + 1 < step || step === 3 ? 'check' : 'clock'"
          :size="18"
          aria-hidden="true"
        />
        <span>{{ label }}</span>
      </li>
    </ol>
    <p v-if="issue" role="status">{{ issue }}</p>
    <p v-else-if="order.status === 'purchased_scheduled'" role="status">
      {{ orderMessage(order) }}
    </p>
    <p v-else-if="step === 1" role="status">
      Ждём подтверждения от платёжной системы.
    </p>
    <p v-else-if="step === 2" role="status">
      Оплата получена. Подготавливаем подписку.
    </p>
    <p v-if="error" role="alert">{{ error }}</p>
    <button
      v-if="resumeURL(order)"
      type="button"
      class="ac-button ac-primary"
      :disabled="opening"
      @click="resume"
    >
      {{
        opening
          ? 'Проверяем счёт…'
          : `Оплатить ${minorMoney(order.amount_minor)}`
      }}
    </button>
    <button
      v-if="error && !resumeURL(order)"
      type="button"
      class="ac-button ac-secondary"
      @click="refresh"
    >
      Обновить статус
    </button>
  </div>
</template>

<script setup>
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { useSubscriptionOrderReads } from '../composables/useSubscriptionOrderReads'
import { minorMoney, orderMessage, resumeURL } from '../model/r1Checkout'
import {
  subscriptionPaymentIssue,
  subscriptionPaymentStep,
  subscriptionPeriod,
} from '../model/subscriptionCheckout'
import { holdPaymentTab, showPaymentPage } from '../model/orderReturn'

const orders = useSubscriptionOrderReads()
const props = defineProps({
  order: { type: Object, required: true },
  channel: { type: String, required: true },
})
const emit = defineEmits(['update:order', 'fulfilled'])
const steps = [
  'Проверяем платёж',
  'Платёж подтверждён',
  'Подписка активирована',
]
const step = computed(() => subscriptionPaymentStep(props.order))
const issue = computed(() => subscriptionPaymentIssue(props.order))
const error = ref('')
const opening = ref(false)
let reading = false
let active = true
let timer

watch(
  step,
  (value) => {
    if (value === 3) emit('fulfilled')
  },
  { immediate: true },
)

async function refresh() {
  if (reading || opening.value || step.value === 3 || document.hidden) return
  const { id, owner_ref: owner } = props.order
  if (['refunded', 'failed'].includes(props.order.status)) return
  reading = true
  try {
    const current = await orders.read(id, owner)
    if (active && props.order.id === id) {
      emit('update:order', current)
      error.value = ''
    }
  } catch {
    if (active) error.value = 'Связь прервалась. Обновим статус автоматически.'
  } finally {
    reading = false
  }
}

async function resume() {
  if (opening.value || !resumeURL(props.order)) return
  const tab = holdPaymentTab(props.channel)
  const { id, owner_ref: owner } = props.order
  opening.value = true
  try {
    const current = await orders.check(id, owner)
    if (active && props.order.id === id) {
      emit('update:order', current)
      showPaymentPage(props.channel, resumeURL(current), tab)
      error.value = ''
    } else tab?.close()
  } catch {
    tab?.close()
    if (active) error.value = 'Не удалось проверить счёт. Повторите попытку.'
  } finally {
    opening.value = false
  }
}

onMounted(() => {
  timer = window.setInterval(refresh, 3000)
  window.addEventListener('focus', refresh)
})
onBeforeUnmount(() => {
  active = false
  window.clearInterval(timer)
  window.removeEventListener('focus', refresh)
})
</script>

<style scoped>
.payment-status,
.payment-status ol {
  display: grid;
  gap: 12px;
}
.payment-status ol {
  list-style: none;
  padding: 0;
  margin: 0;
}
.payment-status li {
  display: flex;
  gap: 10px;
  align-items: center;
  color: var(--m-muted);
}
.payment-status li[aria-current] {
  color: var(--m-text);
  font-weight: 600;
}
.payment-status p {
  margin: 0;
}
</style>
