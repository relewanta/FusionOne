<template>
  <p class="monthly-pricing-note" role="status">
    <template v-if="pricing">
      Базовая подписка — {{ minorMoney(pricing.base_minor) }} за
      {{ pricing.period_days }} {{ dayWord(pricing.period_days) }} UTC,
      {{ pricing.included_devices }}
      {{ deviceWord(pricing.included_devices) }} включены. Допместо —
      {{ minorMoney(pricing.extra_place_minor) }} за тот же срок. При продлении
      выбранные допместа оплачиваются заново. Доплата на остаток периода
      рассчитывается до оплаты.
    </template>
    <template v-else>Стоимость и условия будут показаны до оплаты.</template>
  </p>
</template>
<script setup>
import { dayWord, deviceWord } from '@/shared/lib/format'
import { minorMoney } from '../model/r1Checkout'
import { useMonthlyPricing } from '../composables/useMonthlyPricing'
const pricing = useMonthlyPricing()
</script>
<style scoped>
.monthly-pricing-note {
  font-size: 0.875rem;
  line-height: 1.5;
  color: inherit;
}
</style>
