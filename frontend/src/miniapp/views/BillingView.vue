<template>
  <R1PurchaseFlow
    v-if="config?.r1_checkout === true"
    :owner="user.id || ''"
    channel="miniapp"
    :order-id="resumeOrder(route.query.order)"
    :initial-kind="initialPurchaseKind"
    :embedded="props.embedded"
  />
  <template v-else>
    <div class="billing-content" :class="{ 'is-embedded': props.embedded }">
      <header v-if="!props.embedded">
        <h1 class="m-title">Покупки</h1>
        <p class="m-sub">Подписка и дополнительный трафик.</p>
      </header>
      <div
        v-if="!props.embedded"
        class="purchase-tabs"
        aria-label="Тип покупки"
      >
        <button
          :aria-pressed="target === 'subscription'"
          @click="target = 'subscription'"
        >
          Подписка
        </button>
        <button
          :aria-pressed="target === 'bypass'"
          :disabled="!hasActiveVPN || !hasBought"
          @click="target = 'bypass'"
        >
          Обходной трафик
        </button>
      </div>
      <div class="billing-scroll" tabindex="0" aria-label="Параметры подписки">
        <BypassTraffic
          v-if="target === 'bypass'"
          :active="hasActiveVPN && hasBought"
          @checkout-started="emit('checkout-started')"
          @renew="target = 'subscription'"
        />
        <template v-else>
          <div v-if="!loaded" class="m-error">
            <p>Не удалось загрузить тарифы.</p>
            <button @click="load" class="m-btn-ghost mt-4 w-full">
              Повторить
            </button>
          </div>
          <p v-else-if="!options.length" class="m-note">
            Тарифы пока недоступны. Попробуйте позже.
          </p>
          <template v-else>
            <div class="device-count">
              <div class="device-copy">
                <span>Устройства</span
                ><small
                  >{{ minDevices }} {{ deviceWord(minDevices) }} включено</small
                >
              </div>
              <div class="stepper">
                <button
                  @click="changeDevices(-1)"
                  :disabled="busy || devices <= minDevices"
                  aria-label="Меньше устройств"
                >
                  <AppIcon name="minus" :size="17" />
                </button>
                <strong><AnimatedNumber :value="devices" /></strong>
                <button
                  @click="changeDevices(1)"
                  :disabled="busy || devices >= MAX_DEVICES"
                  aria-label="Больше устройств"
                >
                  <AppIcon name="plus" :size="17" />
                </button>
              </div>
            </div>
            <p v-if="activeDiscount > 0" class="discount-note">
              {{ discountSummary }}
            </p>
            <SubscriptionPlans
              v-model="selectedId"
              :tariffs="tariffs"
              :devices="devices"
              :user="user"
              :disabled="busy"
              @update:model-value="hapticTap"
            />
            <p
              v-if="activeDiscount > 0 && !selectedDiscount"
              class="m-note discount-warning"
            >
              На выбранный тариф промокод не действует. Цена указана без скидки.
            </p>
            <p v-if="selected && devices > minDevices" class="billing-detail">
              В цене учтены дополнительные устройства:
              {{ devices - minDevices }} ×
              {{ money(selected.tariff.extra_device_price) }} ₽ за срок
              подписки, до скидки.
            </p>
            <p v-if="user.scheduled_device_limit > 0" class="billing-detail">
              Учтено запланированное изменение количества устройств.
            </p>
            <p v-if="hasActiveVPN" class="renewal-note">
              Новый срок добавится к оставшемуся.
            </p>
            <PromoCodeField
              v-model="promo"
              :disabled="busy"
              :error="promoError"
              @apply="applyPromo"
            />
          </template>
        </template>
      </div>
      <footer
        v-if="target === 'subscription' && loaded && selected"
        class="payment-summary"
      >
        <div class="total">
          <div>
            <span>К оплате</span
            ><small
              >{{ selected.label }} · {{ devices }}
              {{ deviceWord(devices) }}</small
            >
          </div>
          <strong
            ><AnimatedNumber :value="money(selected.price) + ' ₽'"
          /></strong>
        </div>
        <button
          @click="pay"
          :disabled="busy || !loaded"
          class="m-btn-primary w-full"
        >
          <AppIcon v-if="busy" name="spinner" :size="19" class="m-spin" />{{
            busy ? 'Подождите…' : 'Перейти к оплате'
          }}
        </button>
      </footer>
    </div>
  </template>
</template>
<script setup>
import { resumeOrder } from '@/features/billing/model/orderReturn'
import R1PurchaseFlow from '@/features/billing/components/R1PurchaseFlow.vue'
import { useRoute, useRouter } from 'vue-router'
import AnimatedNumber from '../components/AnimatedNumber.vue'
import PromoCodeField from '@/features/billing/components/PromoCodeField.vue'
import SubscriptionPlans from '@/features/billing/components/SubscriptionPlans.vue'
const props = defineProps({ embedded: Boolean })
const emit = defineEmits(['checkout-started'])
import { useCheckout } from '@/composables/useCheckout'
import BypassTraffic from '@/components/account/BypassTraffic.vue'
import AppIcon from '../components/AppIcon.vue'
import { ref, computed, watch, onMounted } from 'vue'
import { userApi } from '@/api'
import { useMiniappData } from '../composables/useMiniappData'
import { haptic, hapticTap, notify } from '../composables/useTelegram'
import { money, deviceWord, periodLabel } from '@/shared/lib/format'

import {
  MAX_DEVICES,
  subscriptionQuote,
  promoDiscountForTariff,
  promoDiscountSummary,
} from '@/features/billing/model/pricing'
const route = useRoute(),
  router = useRouter()
const target = ref(
  ['bypass', 'devices'].includes(route.query.target)
    ? route.query.target
    : 'subscription',
)
const initialPurchaseKind = computed(() =>
  route.query.target === 'devices'
    ? 'device_extension'
    : route.query.target === 'bypass'
      ? 'bypass_pack'
      : 'ordinary_period',
)
const checkout = useCheckout()
watch(
  () => route.query.target,
  (value) => {
    if (route.path === '/billing')
      target.value = ['bypass', 'devices'].includes(value)
        ? value
        : 'subscription'
  },
)
watch(target, (value) => {
  if (route.path === '/billing')
    router.replace({
      path: '/billing',
      query:
        value === 'bypass'
          ? { target: 'bypass' }
          : value === 'devices'
            ? { target: 'devices' }
            : { target: 'subscription' },
    })
})

const {
  config,
  user,
  loaded,
  error,
  hasActiveVPN,
  hasBought,
  activeDiscount,
  tariffs,
  load,
} = useMiniappData()

const devices = ref(1)
const selectedId = ref(null)
const busy = ref(false)
const promo = ref('')
const promoError = ref('')
const discountSummary = computed(() =>
  promoDiscountSummary(user.value, tariffs.value),
)
const selectedDiscount = computed(() =>
  promoDiscountForTariff(
    user.value,
    tariffs.value.find((t) => t.id === selectedId.value),
  ),
)
let initialized = false

const minDevices = computed(() =>
  Math.max(
    1,
    Number(
      tariffs.value.find((t) => t.id === selectedId.value)?.included_devices ||
        1,
    ),
  ),
)

// Цена считается так же, как на сервере (PricingService.CalculatePriceForDevices):
// базовая цена за включённые устройства + доплата за каждое сверх лимита, затем скидка.
const priceFor = (tariff, count) =>
  subscriptionQuote(tariff, count, promoDiscountForTariff(user.value, tariff))
    .amount

const options = computed(() => {
  const list = tariffs.value.map((t) => {
    const price = priceFor(t, devices.value)
    const days = Math.max(1, Number(t.duration_days || 1))
    return {
      tariff: t,
      label: periodLabel(days),
      days,
      price,
    }
  })
  return list
})

const selected = computed(
  () => options.value.find((o) => o.tariff.id === selectedId.value) || null,
)

watch(
  minDevices,
  (minimum) => {
    devices.value = Math.max(devices.value, minimum)
  },
  { flush: 'sync' },
)

const changeDevices = (delta) => {
  devices.value = Math.min(
    MAX_DEVICES,
    Math.max(minDevices.value, devices.value + delta),
  )
  hapticTap()
}

// Стартовые значения выставляем один раз, когда данные загрузились,
// чтобы фоновое обновление не сбрасывало выбор пользователя.
watch(
  [loaded, tariffs],
  () => {
    if (initialized || !loaded.value || !tariffs.value.length) return
    initialized = true

    const current =
      Number(user.value.scheduled_device_limit || 0) ||
      Number(user.value.devices_count || 0)
    devices.value = Math.min(
      MAX_DEVICES,
      Math.max(minDevices.value, hasBought.value ? current : 0),
    )

    const own = tariffs.value.find((t) => t.id === user.value.tariff_id)
    selectedId.value = own?.id || tariffs.value[0].id
  },
  { immediate: true },
)

const pay = async () => {
  if (!selected.value || busy.value) return
  busy.value = true
  try {
    const purchase = selected.value
    const tariffId = purchase.tariff.id,
      count = devices.value
    const opened = await checkout.start(
      () => userApi.pay(tariffId, count),
      purchase.label + ' · ' + count + ' ' + deviceWord(count),
      {
        kind: 'subscription',
        renewal: hasBought.value,
        amount: purchase.price,
        paymentLabel: purchase.label,
        name: purchase.tariff.name,
        purchaseKey: JSON.stringify([
          'subscription',
          tariffId,
          purchase.days,
          count,
          purchase.price,
        ]),
      },
    )
    if (opened) emit('checkout-started')
  } catch (e) {
    haptic('error')
    notify(e.message || 'Ошибка создания платежа')
  } finally {
    busy.value = false
  }
}

const applyPromo = async () => {
  if (!promo.value.trim() || busy.value) return
  busy.value = true
  promoError.value = ''
  try {
    await userApi.applyPromo(promo.value.trim())
    promo.value = ''
    haptic('success')
    await load()
    notify('Промокод успешно применён!')
  } catch (e) {
    promoError.value = e.message || 'Не удалось применить промокод'
    haptic('error')
  } finally {
    busy.value = false
  }
}

onMounted(load)
</script>
<style scoped>
.billing-content {
  display: flex;
  flex-direction: column;
  gap: 18px;
  max-width: 600px;
  margin: 0 auto;
  padding: 24px;
  min-width: 0;
  width: 100%;
}
.billing-content.is-embedded {
  padding: 0;
  gap: 0;
  overflow: hidden;
}
.billing-scroll {
  display: flex;
  flex-direction: column;
  gap: 18px;
  min-width: 0;
}
.billing-scroll > * {
  flex-shrink: 0;
}
.billing-scroll:focus-visible {
  outline: 2px solid var(--m-link);
  outline-offset: -2px;
  border-radius: 4px;
}
.is-embedded .billing-scroll {
  flex: 1 1 auto;
  min-height: 0;
  overflow-y: auto;
  overscroll-behavior: contain;
  padding: 0 2px 20px;
  scroll-padding-block: 12px;
  scrollbar-width: thin;
  scrollbar-color: var(--m-dim) transparent;
}
.purchase-tabs {
  display: flex;
  gap: 5px;
  padding: 5px;
  border: 1px solid var(--m-line);
  border-radius: 100px;
  background: var(--m-highlight);
}
.purchase-tabs button {
  flex: 1;
  min-height: 42px;
  padding: 8px;
  border-radius: 100px;
  font-size: 13px;
  color: var(--m-muted);
}
.purchase-tabs button[aria-pressed='true'] {
  background: var(--m-surface-2);
  color: var(--m-text);
}
.device-count {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 0 0 18px;
  border-bottom: 1px solid var(--m-line);
}
.device-copy {
  display: grid;
  gap: 5px;
  min-width: 0;
}
.device-copy > span {
  font-size: 15px;
  font-weight: 550;
  color: var(--m-text);
}
.device-copy small {
  font-size: 12px;
  line-height: 1.5;
  color: var(--m-muted);
}
.stepper {
  display: flex;
  align-items: center;
  gap: 0;
  border: 1px solid var(--m-line-strong);
  border-radius: 100px;
  background: var(--m-highlight);
  color: var(--m-text);
  flex: none;
}
.stepper strong {
  min-width: 28px;
  text-align: center;
  font-size: 17px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.stepper button {
  display: grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border-radius: 50%;
}
.stepper button:disabled {
  opacity: 0.3;
}
.stepper button:not(:disabled):hover {
  background: var(--m-highlight);
}
.discount-note {
  font-size: 13px;
  line-height: 1.6;
  color: var(--m-link);
}
.discount-warning,
.billing-detail {
  font-size: 12px;
  line-height: 1.6;
  color: var(--m-muted);
}
.renewal-note {
  font-size: 12px;
  line-height: 1.6;
  color: var(--m-muted);
}
.payment-summary {
  flex: none;
  border-top: 1px solid var(--m-line-strong);
  padding-top: 16px;
  background: var(--m-surface);
}
.is-embedded .payment-summary {
  padding: 16px 0 calc(18px + env(safe-area-inset-bottom));
  background: transparent;
}
.total {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
  min-width: 0;
}
.total > div {
  display: grid;
  gap: 4px;
  min-width: 0;
}
.total > div > span {
  font-size: 12px;
  color: var(--m-muted);
}
.total small {
  font-size: 12px;
  line-height: 1.4;
  color: var(--m-text);
  overflow-wrap: anywhere;
}
.total > strong {
  font-size: 28px;
  font-weight: 650;
  line-height: 1.15;
  letter-spacing: -0.035em;
  white-space: nowrap;
}
.total > strong :deep(.number-reader) {
  font-size: inherit;
}
.is-embedded :deep(.bypass-card) {
  padding: 0;
  border: 0;
  background: transparent;
  box-shadow: none;
}
@media (max-width: 350px) {
  .total > strong {
    font-size: 25px;
  }
  .device-copy small {
    font-size: 11px;
  }
  .billing-content:not(.is-embedded) {
    padding: 18px;
  }
  .is-embedded .billing-scroll {
    gap: 15px;
  }
  .stepper button {
    width: 42px;
  }
}
@media (max-height: 600px) {
  .is-embedded .payment-summary {
    padding-block: 10px;
  }
  .total {
    margin-bottom: 10px;
  }
  .is-embedded .billing-scroll {
    gap: 14px;
  }
}
</style>
