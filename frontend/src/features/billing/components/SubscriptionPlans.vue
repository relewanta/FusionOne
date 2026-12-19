<template>
  <fieldset
    class="subscription-plans"
    :disabled="disabled"
    aria-label="Выбор срока подписки"
  >
    <label
      v-for="plan in choices"
      :key="plan.id"
      class="period-option"
      :class="{ 'is-selected': model === plan.id }"
    >
      <input
        v-model="model"
        type="radio"
        :name="name"
        :value="plan.id"
        :aria-label="plan.name || plan.period"
      />
      <span class="plan-heading">
        <strong>{{ plan.period }}</strong>
        <span v-if="plan.name && plan.name !== plan.period" class="plan-name">{{
          plan.name
        }}</span>
        <span v-if="plan.devices > devices" class="plan-included"
          >{{ plan.devices }} {{ deviceWord(plan.devices) }} включено</span
        >
        <span v-if="plan.discount" class="plan-discount"
          >Скидка {{ plan.discount }}%</span
        >
      </span>
      <span class="plan-amount">
        <span class="plan-full-price"
          ><AnimatedNumber :value="money(plan.amount) + ' ₽'"
        /></span>
        <span class="plan-monthly"
          >{{ plan.approximate ? '≈ ' : ''
          }}<AnimatedNumber :value="money(plan.monthly) + ' ₽ / мес.'"
        /></span>
      </span>
    </label>
    <details v-if="selectedDescription" class="plan-conditions" :key="model">
      <summary aria-label="Подробнее о выбранном тарифе">
        Подробнее о тарифе<AppIcon name="chevron-down" :size="14" />
      </summary>
      <p>{{ selectedDescription }}</p>
    </details>
  </fieldset>
</template>
<script setup>
import { computed } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import AnimatedNumber from '@/miniapp/components/AnimatedNumber.vue'
import { money, periodLabel, deviceWord } from '@/shared/lib/format'
import { subscriptionQuote, promoDiscountForTariff } from '../model/pricing'
const props = defineProps({
  tariffs: { type: Array, default: () => [] },
  devices: { type: Number, required: true },
  user: { type: Object, default: () => ({}) },
  disabled: Boolean,
  name: { type: String, default: 'tariff' },
})
const model = defineModel()
const choices = computed(() =>
  props.tariffs.map((tariff) => {
    const discount = promoDiscountForTariff(props.user, tariff)
    const quote = subscriptionQuote(tariff, props.devices, discount)
    const days = Math.max(1, Number(tariff.duration_days || 1))
    const perMonth = (quote.amount / days) * 30
    const monthly =
      days === 30
        ? quote.amount
        : perMonth < 10
          ? Math.round(perMonth * 100) / 100
          : Math.round(perMonth)
    return {
      id: tariff.id,
      name: tariff.name,
      description: tariff.description,
      period: periodLabel(days),
      ...quote,
      discount,
      monthly,
      approximate: days !== 30 || monthly !== quote.amount,
    }
  }),
)
const selectedDescription = computed(
  () =>
    choices.value.find((plan) => plan.id === model.value)?.description || '',
)
</script>
<style scoped>
.subscription-plans {
  display: grid;
  gap: 10px;
  min-width: 0;
  padding: 0;
  border: 0;
  margin: 0;
  color: var(--m-text);
}
.plans-legend {
  float: left;
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  gap: 12px;
  width: 100%;
  margin: 0 0 4px;
  font-size: 12px;
  font-weight: 500;
  color: var(--m-muted);
}
.plans-legend > span {
  font-size: 11px;
  font-weight: 400;
}
.period-option {
  position: relative;
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 12px;
  align-items: center;
  padding: 20px;
  min-height: 104px;
  min-width: 0;
  border: 1px solid var(--m-line);
  border-radius: 14px;
  background: #ffffff02;
  cursor: pointer;
  transition:
    border-color 0.18s ease,
    background-color 0.18s ease;
}
.period-option::before {
  content: '';
  position: absolute;
  left: 0;
  top: 18px;
  bottom: 18px;
  width: 2px;
  border-radius: 0 2px 2px 0;
  background: #b1d1fc;
  opacity: 0;
  transition: opacity 0.18s ease;
}
.period-option:hover {
  border-color: var(--m-line-strong);
}
.period-option.is-selected {
  border-color: #a9ccff29;
  background: #a6c8ff09;
}
.period-option.is-selected::before {
  opacity: 1;
}
.period-option:has(input:focus-visible) {
  outline: 2px solid var(--m-link);
  outline-offset: 3px;
}
.period-option input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
  inset: 20px auto auto 20px;
}
.subscription-plans:disabled .period-option {
  cursor: wait;
}
.plan-heading {
  display: grid;
  gap: 7px;
  min-width: 0;
  overflow-wrap: anywhere;
}
.plan-heading strong {
  font-size: 20px;
  line-height: 1.25;
  letter-spacing: -0.035em;
  font-weight: 600;
}
.plan-name,
.plan-included {
  font-size: 11px;
  color: var(--m-muted);
  line-height: 1.5;
}
.plan-amount {
  display: grid;
  gap: 8px;
  text-align: right;
  min-width: 0;
}
.plan-full-price {
  font-size: 27px;
  font-weight: 650;
  letter-spacing: -0.04em;
  line-height: 1.15;
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.plan-monthly {
  font-size: 11px;
  line-height: 1.5;
  color: var(--m-muted);
  white-space: nowrap;
  font-variant-numeric: tabular-nums;
}
.plan-discount {
  font-size: 11px;
  color: var(--m-link);
  line-height: 1.5;
}
.plan-conditions {
  margin-top: 1px;
  min-width: 0;
}
.plan-conditions summary {
  display: flex;
  align-items: center;
  gap: 5px;
  width: fit-content;
  min-height: 44px;
  padding: 4px 8px;
  margin-inline-start: -8px;
  border-radius: 8px;
  cursor: pointer;
  list-style: none;
  color: var(--m-link);
  font-size: 13px;
  text-decoration: underline;
  text-underline-offset: 3px;
}
.plan-conditions summary:focus-visible {
  outline: 2px solid var(--m-link);
  outline-offset: 1px;
}
.plan-conditions summary::-webkit-details-marker {
  display: none;
}
.plan-conditions[open] summary > svg {
  transform: rotate(180deg);
}
.plan-conditions p {
  margin-top: 3px;
  font-size: 12px;
  line-height: 1.65;
  color: var(--m-muted);
  white-space: pre-line;
  overflow-wrap: anywhere;
}
@media (max-width: 350px) {
  .period-option {
    padding: 18px 15px;
    gap: 8px;
    min-height: 100px;
  }
  .plan-heading strong {
    font-size: 18px;
  }
  .plan-full-price {
    font-size: 24px;
  }
  .plan-monthly {
    font-size: 10px;
  }
}
@media (prefers-reduced-motion: reduce) {
  .period-option,
  .period-option::before {
    transition: none;
  }
}
</style>
