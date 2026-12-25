<template>
  <section
    v-if="order && label"
    class="ac-card pending-subscription"
    aria-labelledby="pending-subscription-title"
  >
    <h2 id="pending-subscription-title">{{ label }}</h2>
    <p>
      {{
        canResume ? 'Ваша подписка ждёт оплаты.' : 'Обновляем условия подписки.'
      }}
    </p>
    <button
      class="ac-button ac-primary"
      type="button"
      :disabled="opening"
      @click="resume"
    >
      {{
        canResume
          ? `Оплатить ${minorMoney(order.amount_minor)}`
          : 'Проверить статус'
      }}
    </button>
    <p v-if="error" role="alert">{{ error }}</p>
  </section>
  <AccountDialog
    :model-value="Boolean(trackedOrder)"
    title="Ожидание оплаты"
    @update:model-value="close"
  >
    <SubscriptionPaymentStatus
      v-if="trackedOrder"
      v-model:order="trackedOrder"
      :channel="channel"
      @fulfilled="fulfilled"
    />
  </AccountDialog>
</template>

<script setup>
import { computed, onMounted, onBeforeUnmount, ref } from 'vue'
import { useSubscriptionOrderReads } from '../composables/useSubscriptionOrderReads'
import AccountDialog from '@/components/account/AccountDialog.vue'
import SubscriptionPaymentStatus from './SubscriptionPaymentStatus.vue'
import { minorMoney, resumeURL } from '../model/r1Checkout'
import { holdPaymentTab, showPaymentPage } from '../model/orderReturn'

const orders = useSubscriptionOrderReads()
const props = defineProps({
  owner: { type: String, required: true },
  channel: { type: String, required: true },
})
const emit = defineEmits(['fulfilled'])
const order = ref(null)
const trackedOrder = ref(null)
const opening = ref(false)
const error = ref('')
const canResume = computed(() => Boolean(resumeURL(order.value)))
const label = computed(() =>
  canResume.value
    ? 'Почти готово'
    : order.value?.payment_confirmed
      ? 'Платёж подтверждён'
      : '',
)
let timer
let reading = false
let active = true

async function load() {
  if (reading || opening.value || document.hidden) return
  reading = true
  try {
    const current = await orders.current(props.owner)
    if (!active) return
    const previous = order.value
    order.value = current
    if (previous?.id && !order.value) emit('fulfilled')
  } catch {
    // The existing card is refreshed on the next poll or when focus returns.
  } finally {
    reading = false
  }
}

async function resume() {
  if (!order.value || opening.value) return
  if (!canResume.value) {
    trackedOrder.value = order.value
    return
  }
  opening.value = true
  error.value = ''
  const tab = holdPaymentTab(props.channel)
  try {
    const current = await orders.check(order.value.id, props.owner)
    if (!active) {
      tab?.close()
      return
    }
    order.value = current
    trackedOrder.value = current
    showPaymentPage(props.channel, resumeURL(current), tab)
  } catch {
    tab?.close()
    if (active) error.value = 'Не удалось проверить счёт. Повторите попытку.'
  } finally {
    opening.value = false
  }
}

function close() {
  trackedOrder.value = null
  load()
}

function fulfilled() {
  order.value = null
  emit('fulfilled')
}

onMounted(() => {
  load()
  timer = window.setInterval(load, 12000)
  window.addEventListener('focus', load)
})
onBeforeUnmount(() => {
  active = false
  window.clearInterval(timer)
  window.removeEventListener('focus', load)
})
</script>

<style scoped>
.pending-subscription {
  display: grid;
  gap: 8px;
  grid-column: 1 / -1;
}
.pending-subscription h2,
.pending-subscription p {
  margin: 0;
}
.pending-subscription button {
  justify-self: start;
}
</style>
