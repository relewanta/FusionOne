<template>
  <R1PurchaseFlow v-if="r1" :owner="profile.user.id" channel="web" />
  <template v-else>
    <div class="ac-purchase-tabs" aria-label="Тип покупки">
      <button
        :aria-pressed="purchaseTarget === 'subscription'"
        @click="purchaseTarget = 'subscription'"
      >
        Подписка
      </button>
      <button
        :aria-pressed="purchaseTarget === 'bypass'"
        :disabled="!profile.has_active_vpn || !profile.has_bought"
        @click="purchaseTarget = 'bypass'"
      >
        Обходной трафик
      </button>
    </div>
    <BypassTraffic
      v-if="purchaseTarget === 'bypass'"
      :active="profile.has_active_vpn && profile.has_bought"
      @renew="purchaseTarget = 'subscription'"
    />
    <template v-else>
      <div v-if="!activeTariffs.length" class="ac-card ac-empty">
        <AppIcon name="credit-card" :size="32" />
        <h2>Тарифы пока недоступны</h2>
        <p>Попробуйте позже или напишите нам.</p>
        <button
          class="ac-button ac-secondary"
          @click="$emit('navigate', 'help')"
        >
          Открыть помощь
        </button>
      </div>
      <div v-else class="subscription-checkout">
        <section class="subscription-selection">
          <SubscriptionPlans
            v-model="selectedTariffId"
            :tariffs="activeTariffs"
            :devices="renewalDevices(profile.user)"
            :user="profile.user"
            :disabled="actionLoading"
          />
          <p v-if="profile.has_active_vpn" class="web-renewal-note">
            Новый срок добавится к оставшемуся.
          </p>
        </section>
        <section
          v-if="selectedTariff"
          class="ac-card ac-checkout subscription-summary"
        >
          <h2>Ваша подписка</h2>
          <p class="checkout-selection">
            {{ periodLabel(selectedTariff.duration_days) }} ·
            {{ selectedDeviceCount }} {{ deviceWord(selectedDeviceCount) }}
          </p>
          <p
            v-if="selectedDeviceCount > selectedTariff.included_devices"
            class="ac-note"
          >
            Учтены дополнительные устройства:
            {{ selectedDeviceCount - selectedTariff.included_devices }} ×
            {{ money(selectedTariff.extra_device_price) }} ₽ за срок подписки,
            до скидки.
          </p>
          <p v-if="profile.user.scheduled_device_limit > 0" class="ac-note">
            Учтено запланированное изменение количества устройств.
          </p>
          <PromoCodeField
            v-model="promo"
            :disabled="actionLoading"
            @apply="$emit('promo')"
          />
          <p v-if="profile.user.active_discount > 0" class="ac-success">
            {{ discountSummary }}
          </p>
          <p
            v-if="profile.user.active_discount > 0 && !selectedDiscount"
            class="ac-note"
          >
            На этот тариф промокод не действует. Цена указана без скидки.
          </p>
          <div class="ac-total">
            <span>К оплате</span
            ><strong
              ><AnimatedNumber :value="money(selectedTariffPrice) + ' ₽'"
            /></strong>
          </div>
          <button
            class="ac-button ac-primary ac-full"
            :disabled="actionLoading || loading || !!loadError"
            :aria-busy="actionLoading"
            @click="$emit('pay')"
          >
            <AppIcon
              v-if="actionLoading"
              name="spinner"
              :size="18"
              class="ac-spin"
            />
            {{ actionLoading ? 'Создаём счёт…' : 'Перейти к оплате' }}
          </button>
        </section>
      </div>
    </template>
  </template>
</template>
<script setup>
import R1PurchaseFlow from '@/features/billing/components/R1PurchaseFlow.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import SubscriptionPlans from '@/features/billing/components/SubscriptionPlans.vue'
import PromoCodeField from '@/features/billing/components/PromoCodeField.vue'
const props = defineProps({
  profile: { type: Object, required: true },
  r1: Boolean,
  activeTariffs: { type: Array, default: () => [] },
  actionLoading: Boolean,
  loading: Boolean,
  loadError: Boolean,
})
defineEmits(['navigate', 'promo', 'pay'])
import { computed } from 'vue'
import AnimatedNumber from '@/miniapp/components/AnimatedNumber.vue'
import BypassTraffic from '@/components/account/BypassTraffic.vue'
import { money, deviceWord, periodLabel } from '@/shared/lib/format'
import {
  subscriptionQuote,
  renewalDevices,
  promoDiscountForTariff,
  promoDiscountSummary,
} from '@/features/billing/model/pricing'
const selectedTariffId = defineModel('selectedTariffId')
const promo = defineModel('promo', { type: String, default: '' })
const purchaseTarget = defineModel('purchaseTarget', {
  type: String,
  default: 'subscription',
})
const selectedTariff = computed(() =>
  props.activeTariffs.find((t) => t.id === selectedTariffId.value),
)
const selectedDiscount = computed(() =>
  promoDiscountForTariff(props.profile.user, selectedTariff.value),
)
const discountSummary = computed(() =>
  promoDiscountSummary(props.profile.user, props.activeTariffs),
)
const quote = computed(() =>
  selectedTariff.value
    ? subscriptionQuote(
        selectedTariff.value,
        renewalDevices(props.profile.user),
        selectedDiscount.value,
      )
    : { devices: 0, amount: 0 },
)
const selectedDeviceCount = computed(() => quote.value.devices)
const selectedTariffPrice = computed(() => quote.value.amount)
</script>

<style scoped>
.subscription-checkout {
  display: grid;
  grid-template-columns: minmax(0, 1.1fr) minmax(280px, 0.9fr);
  align-items: start;
  gap: 28px;
  margin-top: 24px;
}
.subscription-selection {
  display: grid;
  gap: 22px;
  min-width: 0;
}
.subscription-summary {
  position: sticky;
  top: 100px;
  display: grid;
  gap: 20px;
  margin: 0;
  min-width: 0;
}
.subscription-summary h2 {
  font-size: 20px;
  margin: 0;
}
.checkout-selection {
  font-size: 14px;
  line-height: 1.6;
  color: var(--m-muted);
  margin: 0;
}
.subscription-summary .ac-total {
  padding-top: 20px;
  border-top: 1px solid var(--m-line-strong);
  margin: 0;
}
.subscription-summary .ac-total strong {
  white-space: nowrap;
}
.subscription-summary .ac-note {
  margin: 0;
  font-size: 12px;
}
.web-renewal-note {
  font-size: 12px;
  line-height: 1.6;
  color: var(--m-muted);
  margin: 0;
}
@media (max-width: 960px) {
  .subscription-checkout {
    grid-template-columns: 1fr;
    gap: 24px;
  }
  .subscription-summary {
    position: static;
  }
}
</style>
