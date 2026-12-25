<template>
  <section
    class="purchase-flow"
    :class="{ 'is-embedded': embedded, 'is-miniapp': channel === 'miniapp' }"
    aria-label="Покупка и продление подписки"
  >
    <div
      v-if="!state.options && !state.error"
      class="purchase-loading"
      role="status"
      aria-busy="true"
    >
      <div class="loading-steps" aria-hidden="true">
        <span v-for="step in 3" :key="step" class="loading-step"></span>
      </div>
      <span class="loading-line short" aria-hidden="true"></span>
      <span
        v-for="offer in 3"
        :key="offer"
        class="loading-offer"
        aria-hidden="true"
      ></span>
      <span class="loading-button" aria-hidden="true"></span>
      <span class="sr-only">Загружаем доступные варианты</span>
    </div>

    <div
      v-if="state.error && (!subscription || flowStep !== 'confirm')"
      class="purchase-error"
      role="alert"
    >
      <AppIcon name="alert" :size="18" /><span>{{ state.error }}</span>
    </div>

    <button
      v-if="!state.options && state.error"
      class="purchase-primary"
      type="button"
      :disabled="state.busy"
      @click="loadPurchaseOptions"
    >
      {{ state.busy ? 'Загружаем…' : 'Повторить загрузку' }}
    </button>

    <AccountDialog
      :model-value="Boolean(trackedOrder)"
      title="Ожидание оплаты"
      @update:model-value="closeTracking"
    >
      <SubscriptionPaymentStatus
        v-if="trackedOrder"
        v-model:order="trackedOrder"
        :channel="channel"
        @fulfilled="purchaseFulfilled"
      />
    </AccountDialog>

    <template v-if="state.options">
      <section
        v-if="!subscription && !trackedOrder && unresolvedOrder"
        class="order-notice"
        :class="`is-${state.order.status}`"
        aria-live="polite"
      >
        <div class="order-notice-icon">
          <AppIcon :name="orderIcon" :size="19" />
        </div>
        <div class="order-notice-copy">
          <strong>{{ orderTitle }}</strong>
          <p>{{ orderDescription }}</p>
          <span class="order-summary"
            >{{ state.order.label
            }}<template v-if="state.order.amount_minor">
              · {{ minorMoney(state.order.amount_minor) }}</template
            ></span
          >
        </div>
        <div class="order-actions">
          <button
            v-if="state.order.status === 'pending' && resumeURL(state.order)"
            class="purchase-primary"
            type="button"
            :disabled="state.busy"
            @click="resume"
          >
            Продолжить оплату
          </button>
          <button
            v-if="!['creating'].includes(state.order.status)"
            class="purchase-secondary"
            type="button"
            :disabled="state.busy"
            @click="controller.refresh()"
          >
            <AppIcon
              v-if="state.busy"
              name="spinner"
              :size="16"
              class="spin"
            />{{ state.busy ? 'Проверяем…' : 'Проверить статус' }}
          </button>
        </div>
        <details class="order-technical">
          <summary>Подробности</summary>
          <span
            >{{ orderStatusLabel(state.order) }} ·
            {{ dateTime(state.order.created_at) }}</span
          >
        </details>
      </section>

      <template
        v-if="
          !trackedOrder &&
          (subscription || !unresolvedOrder) &&
          (state.order?.status === 'draft' || flowStep === 'confirm')
        "
      >
        <div v-if="!subscription" class="purchase-step-header">
          <button
            class="purchase-back"
            type="button"
            :disabled="state.busy || blocked"
            @click="editSelection"
          >
            <AppIcon name="arrow-left" :size="18" weight="bold" /> Назад
          </button>
          <nav class="purchase-stepper" aria-label="Шаги покупки">
            <ol>
              <li
                v-for="(step, index) in purchaseSteps"
                :key="step.key"
                :class="{
                  'is-current': index === currentStepIndex,
                  'is-complete': index < currentStepIndex,
                }"
                :aria-current="index === currentStepIndex ? 'step' : undefined"
              >
                <span aria-hidden="true">{{ index + 1 }}</span>
                <span class="sr-only">{{ step.label }}</span>
              </li>
            </ol>
          </nav>
        </div>
        <component
          :is="subscription ? AccountDialog : 'section'"
          v-bind="
            subscription
              ? {
                  modelValue: flowStep === 'confirm',
                  title: 'Подтверждение',
                  busy: state.busy,
                }
              : {
                  class: 'confirmation-card',
                  'aria-labelledby': 'confirm-title',
                }
          "
          @update:model-value="editSelection"
        >
          <div v-if="!subscription" class="confirmation-heading">
            <h3 id="confirm-title">Ваш заказ</h3>
          </div>
          <dl class="confirmation-lines">
            <div>
              <dt>{{ subscription ? 'Срок подписки' : 'Покупка' }}</dt>
              <dd>
                {{
                  subscription
                    ? subscriptionPeriod(selectedOffer?.duration_days)
                    : orderProductLabel
                }}
              </dd>
            </div>
            <div
              v-if="kind === 'ordinary_period' && extraDevicesAmountMinor > 0"
            >
              <dt>Стоимость подписки</dt>
              <dd>
                {{ minorMoney(baseAmountMinor) }}
              </dd>
            </div>
            <div
              v-if="
                kind === 'ordinary_period' &&
                (state.preview?.quantity || state.order?.purchased?.devices)
              "
            >
              <dt>Устройства</dt>
              <dd>
                {{ state.order?.purchased?.devices ?? state.preview?.quantity }}
                {{
                  deviceWord(
                    state.order?.purchased?.devices ?? state.preview?.quantity,
                  )
                }}
              </dd>
            </div>
            <div
              v-if="kind === 'ordinary_period' && extraDevicesAmountMinor > 0"
            >
              <dt>Доплата за устройства</dt>
              <dd>{{ minorMoney(extraDevicesAmountMinor) }}</dd>
            </div>
            <div v-if="kind === 'ordinary_period' && quoteEndDate">
              <dt>Новая дата окончания</dt>
              <dd>{{ quoteEndDate }}</dd>
            </div>
            <template v-else-if="kind !== 'ordinary_period'">
              <div>
                <dt>{{ orderKindLabel(state.order || state.preview) }}</dt>
                <dd>{{ orderProductLabel }}</dd>
              </div>
              <div v-if="kind === 'device_extension' && quoteEndDate">
                <dt>Действуют до</dt>
                <dd>{{ quoteEndDate }}</dd>
              </div>
            </template>
          </dl>
          <label
            v-if="subscription && state.options.payments_available"
            class="checkout-method"
          >
            <span>Способ оплаты</span>
            <select v-model.number="paymentMethod" :disabled="state.busy">
              <option
                v-for="method in state.options.payment_methods"
                :key="method.id"
                :value="method.id"
              >
                {{ method.label }}
              </option>
            </select>
          </label>
          <details
            v-if="subscription"
            class="promo-details"
            :open="promoApplied"
          >
            <summary>
              <AppIcon name="tag" :size="16" />Есть промокод?<AppIcon
                class="promo-chevron"
                name="chevron-down"
                :size="16"
              />
            </summary>
            <div class="promo-entry">
              <label for="purchase-promo">Введите промокод</label>
              <div>
                <input
                  id="purchase-promo"
                  v-model="promoCode"
                  autocomplete="off"
                  autocapitalize="characters"
                  maxlength="64"
                  :disabled="state.busy || blocked"
                  placeholder="Промокод"
                  @keydown.enter.prevent="activatePromo"
                />
                <button
                  type="button"
                  :disabled="state.busy || blocked || !promoCode.trim()"
                  @click="activatePromo"
                >
                  Применить
                </button>
              </div>
              <p v-if="promoApplied" role="status" class="promo-success">
                Промокод применён
                <template v-if="state.preview?.discount_percent">
                  · скидка {{ state.preview.discount_percent }}%
                </template>
                <template v-else-if="state.promoType === 'days'">
                  · дни добавлены к подписке</template
                >
              </p>
            </div>
          </details>
          <div class="confirmed-total">
            <span>Итого к оплате</span
            ><strong>{{
              minorMoney(
                state.order?.amount_minor ?? state.preview?.amount_minor,
              )
            }}</strong>
          </div>
          <p
            v-if="!state.options.payments_available"
            class="purchase-warning"
            role="status"
          >
            {{ paymentsUnavailableMessage }}
            <template v-if="state.preview && !state.order">
              Предварительный расчёт доступен; заказ и счёт не создавались.
            </template>
            <template v-else>
              Сохранённые заказы остаются доступны для проверки статуса.
            </template>
          </p>
          <nav
            v-if="legalLinks.length"
            class="purchase-legal"
            aria-label="Юридические документы"
          >
            <a
              v-for="link in legalLinks"
              :key="link.kind"
              :href="link.href"
              target="_blank"
              rel="noopener noreferrer"
              @click="openLegal"
              >{{ link.label }}</a
            >
          </nav>
          <p
            v-if="subscription && state.error"
            class="purchase-error"
            role="alert"
          >
            {{ state.error }}
          </p>
          <div class="confirmation-actions">
            <button
              class="purchase-primary"
              type="button"
              :disabled="
                state.busy ||
                blocked ||
                !state.options.payments_available ||
                (subscription
                  ? !estimateMatches || !paymentMethod
                  : state.order && !canPay(state.order, state.uncertain))
              "
              @click="createInvoice"
            >
              {{
                state.busy
                  ? 'Готовим счёт…'
                  : subscription
                    ? `Оплатить ${minorMoney(state.preview?.amount_minor)}`
                    : 'Перейти к оплате'
              }}
            </button>
          </div>
        </component>
      </template>

      <template
        v-if="
          !subscription &&
          !trackedOrder &&
          !unresolvedOrder &&
          flowStep !== 'confirm' &&
          state.order &&
          state.order.status !== 'draft'
        "
      >
        <section class="order-result" aria-live="polite">
          <span class="result-mark"
            ><AppIcon
              :name="state.order.status === 'fulfilled' ? 'check' : orderIcon"
              :size="22"
          /></span>
          <h3>{{ resultTitle }}</h3>
          <p>{{ orderMessage(state.order) }}</p>
          <div class="result-summary">
            <span>{{ state.order.label }}</span><strong>{{
              minorMoney(state.order.amount_minor)
            }}</strong>
          </div>
          <div class="confirmation-actions">
            <button
              class="purchase-secondary"
              type="button"
              :disabled="state.busy"
              @click="controller.refresh()"
            >
              {{ state.busy ? 'Обновляем…' : 'Обновить статус' }}
            </button>
            <button
              v-if="!blocked"
              class="purchase-primary"
              type="button"
              :disabled="state.busy"
              @click="startNew"
            >
              Новая покупка
            </button>
          </div>
        </section>
      </template>

      <template v-if="subscription || (!state.order && flowStep !== 'confirm')">
        <div v-if="!subscription" class="purchase-step-header">
          <nav class="purchase-stepper" aria-label="Шаги покупки">
            <ol>
              <li
                v-for="(step, index) in purchaseSteps"
                :key="step.key"
                :class="{
                  'is-current': index === currentStepIndex,
                  'is-complete': index < currentStepIndex,
                }"
                :aria-current="index === currentStepIndex ? 'step' : undefined"
              >
                <span aria-hidden="true">{{ index + 1 }}</span>
                <span class="sr-only">{{ step.label }}</span>
              </li>
            </ol>
          </nav>
        </div>
        <form class="selection-form" @submit.prevent="reviewOrder">
          <fieldset
            v-if="subscription"
            class="offer-list"
            :disabled="state.busy || blocked"
          >
            <legend>Срок подписки</legend>
            <label
              v-for="offer in periodOptions"
              :key="offer.id"
              class="offer-option"
              :class="{ 'is-selected': product === offer.id }"
            >
              <input
                v-model="product"
                type="radio"
                name="r1-offer"
                :value="offer.id"
                :disabled="state.busy || blocked"
                @change="selectOffer(offer)"
              />
              <span class="offer-copy">
                <strong class="offer-duration">{{
                  subscriptionPeriod(offer.duration_days)
                }}</strong>
              </span>
              <span class="offer-price">
                <strong>{{ minorMoney(offer.amount_minor) }}</strong>
                <small
                  >{{
                    minorMoney(
                      Math.round(
                        offer.amount_minor /
                          subscriptionMonths(offer.duration_days),
                      ),
                    )
                  }}
                  / месяц</small
                >
              </span>
            </label>
          </fieldset>

          <section v-if="subscription && selectedOffer" class="quantity-panel">
            <div class="quantity-row">
              <span>
                <strong>Условия подписки</strong>
                <small
                  >{{ subscriptionPeriod(selectedOffer.duration_days) }} ·
                  {{ quantity }} {{ deviceWord(quantity) }}</small
                >
              </span>
            </div>
            <p v-if="selectedOffer.description" class="offer-description">
              {{ selectedOffer.description }}
            </p>
            <div class="confirmed-total" aria-live="polite">
              <span>Итого</span>
              <strong>{{
                estimateMatches
                  ? minorMoney(state.preview.amount_minor)
                  : estimatePending || state.busy
                    ? 'Рассчитываем…'
                    : '—'
              }}</strong>
            </div>
          </section>
          <p v-if="subscription && !periodOptions.length" role="status">
            Доступных сроков подписки пока нет.
          </p>

          <fieldset
            v-if="flowStep === 'tariff' && kind === 'bypass_pack'"
            class="offer-list"
            :disabled="state.busy || blocked"
          >
            <legend>Выберите пакет</legend>
            <label
              v-for="pack in state.options.packages"
              :key="pack.id"
              class="offer-option"
              :class="{ 'is-selected': product === pack.id }"
            >
              <input
                v-model="product"
                type="radio"
                name="r1-package"
                :value="pack.id"
                :disabled="state.busy || blocked"
              />
              <span class="offer-copy"
                ><strong class="offer-duration">{{
                  pack.name || trafficLabel(pack.bytes || pack.traffic_bytes)
                }}</strong></span
              >
              <span class="offer-price">{{
                minorMoney(pack.price_minor)
              }}</span>
            </label>
          </fieldset>

          <div
            v-if="
              !subscription && flowStep === 'devices' && kind !== 'bypass_pack'
            "
            class="quantity-panel"
          >
            <div class="quantity-row">
              <span
                ><strong>{{
                  kind === 'device_extension'
                    ? 'Дополнительные места'
                    : 'Устройства'
                }}</strong
                ><small>{{ quantityHelp }}</small></span
              >
              <div
                class="quantity-control"
                :aria-label="`${quantity} ${deviceWord(quantity)}`"
              >
                <button
                  type="button"
                  aria-label="Уменьшить число устройств"
                  :disabled="state.busy || blocked || quantity <= minimum"
                  @click="quantity = Math.max(minimum, quantity - 1)"
                >
                  <AppIcon name="minus" :size="17" />
                </button>
                <output aria-live="polite">{{ quantity }}</output>
                <button
                  type="button"
                  aria-label="Увеличить число устройств"
                  :disabled="state.busy || blocked || quantity >= maximum"
                  @click="quantity = Math.min(maximum, quantity + 1)"
                >
                  <AppIcon name="plus" :size="17" />
                </button>
              </div>
            </div>
            <div class="quantity-breakdown">
              <span
                ><strong>{{
                  kind === 'device_extension'
                    ? (state.options.conditions.current?.devices || 0) +
                      quantity
                    : quantity
                }}</strong>
                {{
                  deviceWord(
                    kind === 'device_extension'
                      ? (state.options.conditions.current?.devices || 0) +
                          quantity
                      : quantity,
                  )
                }}
                всего</span
              >
              <span v-if="kind === 'ordinary_period' && selectedOffer">
                {{ Math.max(0, quantity - selectedOffer.included_devices) }}
                доп.
                {{
                  deviceWord(
                    Math.max(0, quantity - selectedOffer.included_devices),
                  )
                }}
              </span>
            </div>
            <div class="purchase-estimate" aria-live="polite">
              <template v-if="estimatePending">
                <span>Пересчитываем стоимость…</span>
              </template>
              <template v-else-if="estimateMatches">
                <span
                  >Дополнительные устройства
                  <strong>{{
                    minorMoney(state.preview.extra_devices_amount_minor)
                  }}</strong></span
                >
                <span
                  >Итого
                  <strong>{{
                    minorMoney(state.preview.amount_minor)
                  }}</strong></span
                >
                <small v-if="state.preview.discount_percent">
                  Учтена скидка
                  {{ state.preview.discount_percent }}%.
                </small>
              </template>
              <span v-else>Стоимость появится после расчёта.</span>
            </div>
          </div>

          <button
            v-if="!subscription || periodOptions.length"
            class="purchase-primary continue-button"
            type="submit"
            :disabled="
              state.busy ||
              estimatePending ||
              blocked ||
              !product ||
              maximum < minimum
            "
          >
            {{
              state.busy
                ? 'Считаем стоимость…'
                : subscription
                  ? 'Оплатить'
                  : 'К стоимости и сроку'
            }}
          </button>
        </form>
      </template>
    </template>
  </section>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import AccountDialog from '@/components/account/AccountDialog.vue'
import SubscriptionPaymentStatus from './SubscriptionPaymentStatus.vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import { loadPublicLegalMetadata } from '@/features/legal/composables/publicLegal'
import {
  purchaseQuantityMaximum,
  canPay,
  resumeURL,
  minorMoney,
  orderMessage,
  orderStatusLabel,
  isUnresolvedOrder,
} from '../model/r1Checkout'
import { useR1Checkout } from '../composables/useR1Checkout'
import {
  holdPaymentTab,
  resumeOrder,
  showPaymentPage,
} from '../model/orderReturn'
import {
  forgetSubscriptionIntent,
  rememberSubscriptionIntent,
  subscriptionOffers,
  subscriptionMonths,
  subscriptionPeriod,
  subscriptionTracking,
} from '../model/subscriptionCheckout'
import {
  deviceWord,
  formatDateTime,
  periodLabel,
  formatDate,
} from '@/shared/lib/format'

const props = defineProps({
  owner: { type: String, required: true },
  channel: { type: String, required: true },
  orderId: { type: String, default: '' },
  initialKind: { type: String, default: 'ordinary_period' },
  embedded: Boolean,
})
const emit = defineEmits(['close-tracking'])
const state = reactive({})
const subscription = computed(() => kind.value === 'ordinary_period')
const paymentMethod = ref(0)
const trackedOrder = ref(null)
let pendingIntent = null
let paymentTab = null
const periodOptions = computed(() =>
  subscriptionOffers(state.options?.offers || []),
)
function purchaseFulfilled() {
  window.dispatchEvent(new Event('fusion:purchase-fulfilled'))
}
const controller = useR1Checkout(() => props.channel, state)
const publicConfig = ref(null)
const estimatePending = ref(false)
const kind = ref(
  ['ordinary_period', 'device_extension', 'bypass_pack'].includes(
    props.initialKind,
  )
    ? props.initialKind
    : 'ordinary_period',
)
const product = ref(''),
  quantity = ref(1),
  grant = ref(''),
  promoCode = ref(''),
  promoApplied = ref(false),
  flowStep = ref(
    props.initialKind === 'device_extension' ? 'devices' : 'tariff',
  )
watch(flowStep, () => {
  window.scrollTo({ top: 0, behavior: 'instant' })
})
const maximum = computed(() =>
  purchaseQuantityMaximum(state.options, kind.value),
)
const availableKinds = computed(() => {
  const options = state.options
  if (!options) return []
  const kinds = []
  if (options.offers?.length) kinds.push('ordinary_period')
  if (options.conditions.current?.source_kind === 'paid')
    kinds.push('device_extension')
  if (options.packages?.length) kinds.push('bypass_pack')
  return kinds
})
const legalLinks = computed(() => {
  const config = publicConfig.value || {}
  const landing = String(config.landing_url || '').replace(/\/$/, '')
  return [
    ['terms', 'Пользовательское соглашение', config.terms_url],
    ['rules', 'Правила использования', config.rules_url],
    ['privacy', 'Политика конфиденциальности', config.privacy_url],
  ]
    .filter(([, , url]) =>
      /^\/api\/public\/legal\/[a-f0-9]{64}\/(terms|rules|privacy)$/.test(
        url || '',
      ),
    )
    .map(([kind, label]) => ({
      kind,
      label,
      href: `${landing}/documents/${kind}`,
    }))
})
const selectedOffer = computed(
  () =>
    state.options?.offers.find((offer) => offer.id === product.value) || null,
)
const selectedPackage = computed(
  () =>
    state.options?.packages.find((pack) => pack.id === product.value) || null,
)
const estimateMatches = computed(() => {
  const preview = state.preview
  if (!preview || !state.options) return false
  const productRef =
    kind.value === 'device_extension'
      ? state.options.conditions.current?.id
      : product.value
  return (
    preview.kind === kind.value &&
    preview.product_ref === productRef &&
    preview.quantity === quantity.value &&
    preview.revision === Number(state.options.conditions.revision)
  )
})
const purchasedOffer = computed(
  () =>
    state.options?.offers.find(
      (offer) => offer.id === state.order?.purchased?.offer_id,
    ) || selectedOffer.value,
)
const baseAmountMinor = computed(
  () =>
    state.preview?.base_amount_minor ??
    state.order?.purchased?.base_minor ??
    purchasedOffer.value?.base_minor ??
    0,
)
const extraDevicesAmountMinor = computed(() => {
  if (state.preview) return state.preview.extra_devices_amount_minor
  const total = state.order?.amount_minor,
    base = state.order?.purchased?.base_minor
  return Number.isSafeInteger(total) && Number.isSafeInteger(base)
    ? Math.max(0, total - base)
    : 0
})
const minimum = computed(() =>
  kind.value === 'device_extension'
    ? 1
    : selectedOffer.value?.included_devices || 1,
)
const blocked = computed(
  () =>
    !subscription.value && (state.uncertain || isUnresolvedOrder(state.order)),
)
const unresolvedOrder = computed(() => blocked.value && Boolean(state.order))
const purchaseSteps = computed(() =>
  kind.value === 'device_extension'
    ? [
        { key: 'devices', label: 'Количество' },
        { key: 'confirm', label: 'Оплата' },
      ]
    : [
        { key: 'tariff', label: 'Пакет' },
        { key: 'confirm', label: 'Оплата' },
      ],
)
const currentStepIndex = computed(() =>
  Math.max(
    0,
    purchaseSteps.value.findIndex((step) => step.key === flowStep.value),
  ),
)
const quantityHelp = computed(() =>
  kind.value === 'device_extension'
    ? `Сейчас ${state.options?.conditions.current?.devices || 0} мест · добавьте ещё`
    : `${selectedOffer.value?.included_devices || 0} ${deviceWord(selectedOffer.value?.included_devices || 0)} включено`,
)
const orderIcon = computed(() =>
  ['paid', 'access_pending'].includes(state.order?.status)
    ? 'spinner'
    : state.order?.status === 'pending' ||
        (state.order?.status === 'expired' &&
          state.order?.attempt_state === 'pending')
      ? 'credit-card'
      : 'clock',
)
const orderTitle = computed(() =>
  state.order?.status === 'pending'
    ? 'Счёт готов'
    : state.order?.status === 'expired' &&
        state.order?.attempt_state === 'pending'
      ? 'Счёт ещё открыт у провайдера'
      : state.order?.status === 'resolution_required' &&
          ['creating', 'unknown', 'pending'].includes(
            state.order?.attempt_state,
          )
        ? 'Не оплачивайте этот счёт'
        : ['paid', 'access_pending'].includes(state.order?.status)
          ? 'Платёж получен'
          : 'Проверяем платёж',
)
const orderDescription = computed(() =>
  state.order?.status === 'pending'
    ? 'Оплатите существующий счёт. Повторно оформлять покупку не нужно.'
    : state.order?.status === 'expired' &&
        state.order?.attempt_state === 'pending'
      ? 'Срок счёта в приложении истёк, но провайдер ещё ожидает оплату. Новый счёт пока создать нельзя.'
      : state.order?.status === 'resolution_required' &&
          ['creating', 'unknown', 'pending'].includes(
            state.order?.attempt_state,
          )
        ? 'Этот счёт проверяется у провайдера. Не оплачивайте его и не создавайте новый, пока проверка не завершится.'
        : state.order?.status === 'paid' ||
            state.order?.status === 'access_pending'
          ? 'Подготавливаем доступ. Повторная оплата не нужна.'
          : 'Не создавайте новый счёт, пока проверяем результат.',
)
const resultTitle = computed(() =>
  state.order?.status === 'fulfilled'
    ? 'Покупка готова'
    : state.order?.status === 'purchased_scheduled'
      ? 'Продление запланировано'
      : state.order?.status === 'refunded'
        ? 'Покупка возвращена'
        : state.order?.status === 'expired'
          ? 'Срок счёта истёк'
          : state.order?.status === 'cancelled'
            ? 'Счёт отменён'
            : state.order?.status === 'failed'
              ? 'Оплата не прошла'
              : 'Покупка обновлена',
)
const orderProductLabel = computed(() => {
  const order = state.order
  const purchased = order?.purchased
  if (!order && state.preview?.kind === 'ordinary_period') {
    const term = selectedOffer.value
    return term
      ? `${periodLabel(term.duration_days)} · ${state.preview.quantity} ${deviceWord(state.preview.quantity)}`
      : 'Подписка'
  }
  if (!order && state.preview?.kind === 'device_extension')
    return `Дополнительные места · ${state.preview.quantity} ${deviceWord(state.preview.quantity)}`
  if (!order || !purchased) return 'Условия покупки'
  if (order.kind === 'ordinary_period') {
    const term = purchasedOffer.value
    const duration = purchased.duration_days || term?.duration_days
    const devices = purchased.devices || term?.included_devices
    if (duration && devices)
      return `${periodLabel(duration)} · ${devices} ${deviceWord(devices)}`
    return 'Подписка'
  }
  if (order.kind === 'device_extension') {
    return purchased.quoted_end
      ? `Дополнительное место · до ${formatDate(purchased.quoted_end)}`
      : 'Дополнительное место'
  }
  if (order.kind === 'bypass_pack') {
    return trafficLabel(purchased.bytes || selectedPackage.value?.bytes)
  }
  return 'Покупка'
})
const quoteEndDate = computed(() => {
  const end =
    state.order?.allocation?.end ||
    state.order?.purchased?.quoted_end ||
    state.preview?.allocation?.end ||
    state.preview?.quoted_end
  return end ? formatDate(end) : ''
})
const paymentsUnavailableMessage = computed(() => {
  const messages = {
    payment_integration_not_configured:
      'Оплата пока не настроена. Администратору нужно подключить платёжную интеграцию.',
    payment_limits_not_configured:
      'Оплата временно недоступна: администратору нужно настроить платёжные ограничения.',
    sales_closed: 'Продажи сейчас закрыты.',
    recovery_hold:
      'Покупки временно приостановлены на время проверки безопасности.',
  }
  return (
    messages[state.options?.payments_unavailable_reason] ||
    'Оплата сейчас недоступна. Администратор должен проверить настройки платежей.'
  )
})
const dateTime = formatDateTime
const trafficLabel = (bytes) => {
  const gb = Number(bytes) / 1e9
  return Number.isFinite(gb) ? `${Number(gb.toFixed(2))} ГБ` : 'Пакет трафика'
}
function orderKindLabel(order) {
  return (
    {
      ordinary_period: 'Подписка',
      device_extension: 'Дополнительное место',
      bypass_pack: 'Обходной трафик',
    }[order?.kind] || 'Покупка'
  )
}
function selectOffer(offer) {
  if (!offer) return
  if (subscription.value) {
    quantity.value = offer.devices
    grant.value = ''
    promoApplied.value = false
    return
  }
  quantity.value = Math.min(
    maximum.value || 10,
    Math.max(
      Number(offer.included_devices) || 1,
      Number(state.options.conditions.current?.devices) || 1,
    ),
  )
}
async function activatePromo() {
  if (subscription.value) state.order = null
  else if (state.order?.status === 'draft') {
    if (!(await controller.newPurchase())) return
  }
  if (await controller.applyPromo(promoCode.value)) {
    promoCode.value = ''
    grant.value = state.promoGrantRef || ''
    if (state.promoType === 'days') {
      quantity.value = selectedOffer.value?.devices || quantity.value
      purchaseFulfilled()
    }
    promoApplied.value = await controller.estimate(
      selectionRequest(),
      grant.value,
    )
    if (
      !promoApplied.value ||
      (grant.value && !state.preview?.discount_percent)
    ) {
      promoApplied.value = false
      grant.value = ''
      if (await controller.estimate(selectionRequest()))
        state.error = 'Промокод не действует для выбранного срока.'
    }
    if (!subscription.value) await reviewOrder()
  }
}
function selectionRequest() {
  return {
    kind: kind.value,
    product_ref:
      kind.value === 'device_extension'
        ? state.options.conditions.current.id
        : product.value,
    quantity: kind.value === 'bypass_pack' ? 1 : quantity.value,
  }
}
let estimateTimer = 0
let estimateRevision = 0
watch(
  [
    kind,
    flowStep,
    product,
    quantity,
    grant,
    () => state.options?.conditions?.revision,
  ],
  () => {
    estimateRevision++
    const revision = estimateRevision
    window.clearTimeout(estimateTimer)
    if (
      (!subscription.value && flowStep.value !== 'devices') ||
      (subscription.value && flowStep.value !== 'tariff') ||
      kind.value === 'bypass_pack' ||
      !state.options ||
      !product.value ||
      blocked.value
    ) {
      estimatePending.value = false
      return
    }
    state.preview = null
    estimatePending.value = true
    estimateTimer = window.setTimeout(async () => {
      while (state.busy && revision === estimateRevision)
        await new Promise((resolve) => window.setTimeout(resolve, 40))
      if (revision !== estimateRevision) return
      await controller.estimate(
        selectionRequest(),
        kind.value === 'ordinary_period' ? grant.value : '',
      )
      if (revision === estimateRevision) estimatePending.value = false
    }, 140)
  },
  { flush: 'post' },
)
onBeforeUnmount(() => {
  estimateRevision++
  window.clearTimeout(estimateTimer)
  paymentTab?.close()
  controller.bind('')
})
async function reviewOrder() {
  if (!product.value) return
  if (subscription.value) {
    if (
      estimateMatches.value ||
      (await controller.estimate(selectionRequest(), grant.value))
    )
      flowStep.value = 'confirm'
    return
  }
  if (state.options.payments_available) {
    const success = await controller.select(
      selectionRequest(),
      kind.value === 'ordinary_period' ? grant.value : '',
    )
    if (success && state.order?.status === 'draft') flowStep.value = 'confirm'
    return
  }
  const success = await controller.estimate(
    selectionRequest(),
    kind.value === 'ordinary_period' ? grant.value : '',
  )
  if (success && state.preview) flowStep.value = 'confirm'
}
async function createInvoice() {
  if (!state.options?.payments_available || state.busy) return
  if (subscription.value) {
    if (!estimateMatches.value || !paymentMethod.value) return
    const owner = props.owner
    const preview = state.preview
    const parameters = {
      selection: {
        ...selectionRequest(),
        schema_version: 1,
        owner_ref: owner,
        currency: preview.currency,
        revision: preview.revision,
      },
      grant: preview.discount_grant_ref || '',
      method: paymentMethod.value,
      amount: preview.amount_minor,
    }
    const fingerprint = JSON.stringify(parameters)
    if (pendingIntent?.fingerprint !== fingerprint) {
      let storage
      try {
        storage = window.sessionStorage
      } catch {
        // The current checkout still keeps its key in memory.
      }
      pendingIntent = {
        fingerprint,
        value: rememberSubscriptionIntent(storage, owner, parameters, () =>
          crypto.randomUUID(),
        ),
      }
    }
    const tab = holdPaymentTab(props.channel)
    paymentTab = tab
    const success = await controller.confirmSubscription(pendingIntent.value)
    paymentTab = null
    if (
      !success ||
      owner !== props.owner ||
      !state.order ||
      state.order.status === 'draft'
    ) {
      if (
        owner === props.owner &&
        [
          'payment_not_sent',
          'verified_email_required',
          'provider_rejected',
        ].includes(state.errorCode)
      ) {
        pendingIntent = null
        state.order = null
        forgetSubscriptionIntent(owner)
      }
      tab?.close()
      return
    }
    forgetSubscriptionIntent(owner)
    pendingIntent = null
    trackedOrder.value = state.order
    subscriptionTracking(owner, state.order.id)
    flowStep.value = 'tariff'
    await nextTick()
    showPaymentPage(props.channel, resumeURL(trackedOrder.value), tab)
    return
  }
  if (!state.order && state.preview) {
    const success = await controller.select(
      {
        kind: kind.value,
        product_ref:
          kind.value === 'device_extension'
            ? state.options.conditions.current.id
            : product.value,
        quantity: kind.value === 'bypass_pack' ? 1 : quantity.value,
      },
      kind.value === 'ordinary_period' ? grant.value : '',
    )
    if (!success || state.order?.status !== 'draft') return
  }
  await controller.pay()
}
async function editSelection() {
  if (subscription.value) {
    const reprice = ['selection_changed', 'discount_unavailable'].includes(
      state.errorCode,
    )
    state.order = null
    state.error = ''
    flowStep.value = 'tariff'
    if (reprice) {
      state.preview = null
      if (await controller.load({ includeHistory: false })) {
        const offer =
          periodOptions.value.find(({ id }) => id === product.value) ||
          periodOptions.value[0]
        product.value = offer?.id || ''
        selectOffer(offer)
        if (
          !state.options.payment_methods?.some(
            ({ id }) => id === paymentMethod.value,
          )
        )
          paymentMethod.value = state.options.payment_methods?.[0]?.id || 0
      }
    }
    return
  }
  if (state.order) {
    if (await controller.newPurchase()) {
      state.preview = null
      flowStep.value =
        kind.value === 'ordinary_period'
          ? 'devices'
          : kind.value === 'device_extension'
            ? 'devices'
            : 'tariff'
    }
  } else {
    state.preview = null
    flowStep.value =
      kind.value === 'ordinary_period' || kind.value === 'device_extension'
        ? 'devices'
        : 'tariff'
  }
}
async function startNew() {
  await controller.newPurchase()
  state.preview = null
  flowStep.value = kind.value === 'device_extension' ? 'devices' : 'tariff'
}
function closeTracking() {
  if (subscription.value) subscriptionTracking(props.owner, '')
  trackedOrder.value = null
  state.order = null
  if (props.orderId) emit('close-tracking')
  if (subscription.value) controller.load({ includeHistory: false })
}
function resume() {
  const url = resumeURL(state.order)
  if (!url) return
  if (window.Telegram?.WebApp?.openLink) window.Telegram.WebApp.openLink(url)
  else window.location.assign(url)
}
function openLegal(event) {
  const url = event.currentTarget.href
  if (window.Telegram?.WebApp?.openLink) {
    event.preventDefault()
    window.Telegram.WebApp.openLink(url)
  }
}
async function loadPurchaseOptions() {
  if (!(await controller.load({ includeHistory: !subscription.value }))) return
  if (state.options) {
    paymentMethod.value = state.options.payment_methods?.[0]?.id || 0
    if (!subscription.value && !availableKinds.value.includes(kind.value))
      kind.value = availableKinds.value[0] || 'ordinary_period'
    if (
      props.initialKind === 'device_extension' &&
      !availableKinds.value.includes('device_extension')
    ) {
      flowStep.value = 'tariff'
    } else {
      flowStep.value = kind.value === 'device_extension' ? 'devices' : 'tariff'
    }
    if (kind.value === 'ordinary_period') {
      product.value = periodOptions.value[0]?.id || ''
      selectOffer(periodOptions.value[0])
    } else if (kind.value === 'bypass_pack')
      product.value = state.options.packages[0]?.id || ''
    else if (kind.value === 'device_extension') {
      product.value = state.options.conditions.current?.id || ''
      quantity.value = 1
    }
  }
}
watch(
  [() => props.owner, () => props.orderId, () => props.initialKind],
  async ([owner]) => {
    controller.bind(owner)
    trackedOrder.value = null
    pendingIntent = null
    kind.value = [
      'ordinary_period',
      'device_extension',
      'bypass_pack',
    ].includes(props.initialKind)
      ? props.initialKind
      : 'ordinary_period'
    flowStep.value =
      props.initialKind === 'device_extension' ? 'devices' : 'tariff'
    product.value = ''
    promoCode.value = ''
    promoApplied.value = false
    grant.value = ''
    if (!owner) return
    await loadPurchaseOptions()
    if (publicConfig.value === null) {
      try {
        publicConfig.value = await loadPublicLegalMetadata()
      } catch {
        publicConfig.value = {}
      }
    }
    if (props.initialKind !== 'ordinary_period' && !blocked.value)
      state.order = null
    const id =
      resumeOrder(props.orderId) ||
      (subscription.value && subscriptionTracking(owner))
    if (id) {
      await controller.refresh(id, { verify: false })
      if (state.order && state.order.status !== 'draft')
        trackedOrder.value = state.order
    }
    if (state.order?.status === 'draft') flowStep.value = 'confirm'
  },
  { immediate: true },
)
</script>

<style scoped>
.purchase-flow {
  display: grid;
  gap: 14px;
  min-width: 0;
  color: var(--m-text, #f1f3f6);
}
.purchase-flow.is-embedded {
  width: 100%;
  min-width: 0;
}
.purchase-flow.is-miniapp {
  width: 100%;
  max-width: 600px;
  margin: 0 auto;
  padding: 0 24px 26px;
}
.purchase-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}
.purchase-heading h2 {
  margin: 5px 0 2px;
  font-size: clamp(24px, 6vw, 30px);
  line-height: 1.2;
  font-weight: 660;
  letter-spacing: -0.04em;
}
.purchase-kicker {
  margin: 0;
  color: var(--m-link, #9dc8ff);
  font-size: 11px;
  font-weight: 650;
  letter-spacing: 0.07em;
  text-transform: uppercase;
}
.purchase-subtitle {
  margin: 0;
  color: var(--m-muted, #aab2be);
  font-size: 13px;
  line-height: 1.5;
}
.selection-form {
  display: grid;
  gap: 13px;
}
.product-types,
.offer-list {
  display: grid;
  gap: 8px;
  min-width: 0;
  padding: 0;
  border: 0;
  margin: 0;
}
.product-types legend,
.offer-list legend {
  width: 100%;
  margin-bottom: 3px;
  font-size: 13px;
  font-weight: 650;
}
.product-types {
  grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
}
.product-types legend {
  grid-column: 1/-1;
}
.product-types button {
  display: grid;
  justify-items: start;
  align-content: start;
  gap: 8px;
  min-height: 74px;
  padding: 12px;
  border: 1px solid var(--m-line, #ffffff18);
  border-radius: 14px;
  background: var(--m-highlight, #ffffff05);
  color: var(--m-text, #f1f3f6);
  font: inherit;
  font-size: 12px;
  text-align: left;
}
.product-types button[aria-pressed='true'] {
  border-color: var(--m-link, #9dc8ff);
  background: color-mix(in srgb, var(--m-link, #9dc8ff) 10%, transparent);
}
.offer-option {
  position: relative;
  display: flex;
  align-items: center;
  gap: 11px;
  min-height: 64px;
  padding: 12px 15px;
  border: 1px solid var(--m-line-strong, #ffffff18);
  border-radius: 20px;
  background: var(--m-card-fill, #ffffff04);
  cursor: pointer;
}
.offer-option.is-selected {
  border-color: var(--m-link, #9dc8ff);
  background:
    radial-gradient(ellipse at 0% 0%, #6ab9f52e, transparent 85%), #95a5eb0f;
}
.offer-option input {
  width: 18px;
  height: 18px;
  flex: none;
  accent-color: var(--m-link, #9dc8ff);
}
.offer-copy {
  display: grid;
  gap: 4px;
  min-width: 0;
  flex: 1;
}
.offer-copy strong {
  font-size: 14px;
  line-height: 1.3;
}
.offer-copy small {
  color: var(--m-muted, #aab2be);
  font-size: 11px;
}
.checkout-method {
  display: grid;
  gap: 6px;
  margin: 14px 0;
}
.checkout-method select {
  color: var(--m-text);
  background: var(--m-surface, var(--m-bg));
  border: 1px solid var(--m-line-strong);
  border-radius: 12px;
  padding: 10px 12px;
}
.offer-price {
  font-size: 13px;
  font-weight: 650;
  white-space: nowrap;
}
.offer-description {
  margin: 1px 0 0;
  color: var(--m-muted, #aab2be);
  font-size: 12px;
  line-height: 1.5;
}
.quantity-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  min-height: 58px;
  padding: 9px 2px;
  border-bottom: 1px solid var(--m-line, #ffffff12);
}
.quantity-row > span {
  display: grid;
  gap: 3px;
}
.quantity-row strong {
  font-size: 13px;
}
.quantity-row small {
  font-size: 11px;
  color: var(--m-muted, #aab2be);
}
.quantity-control {
  display: flex;
  align-items: center;
  gap: 9px;
}
.quantity-control button {
  display: grid;
  place-items: center;
  width: 42px;
  height: 42px;
  border: 1px solid var(--m-line, #ffffff20);
  border-radius: 13px;
  background: transparent;
  color: inherit;
}
.quantity-control output {
  min-width: 20px;
  text-align: center;
  font-size: 17px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.quantity-control button:disabled {
  opacity: 0.4;
}
.promo-details {
  border-bottom: 1px solid var(--m-line, #ffffff16);
}
.promo-details summary {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 44px;
  color: var(--m-link, #9dc8ff);
  font-size: 13px;
  cursor: pointer;
}
.promo-entry {
  display: grid;
  gap: 7px;
  padding: 2px 0 12px;
}
.promo-entry label {
  font-size: 12px;
  color: var(--m-muted, #b6bfca);
}
.promo-entry > div {
  display: flex;
  min-height: 46px;
  border: 1px solid var(--m-line-strong, #ffffff20);
  border-radius: 12px;
  overflow: hidden;
}
.promo-entry input {
  flex: 1;
  min-width: 0;
  border: 0;
  padding: 10px 12px;
  background: transparent;
  color: var(--m-text, #f1f3f6);
  font: inherit;
  font-size: 14px;
}
.promo-entry button {
  padding: 0 12px;
  border: 0;
  border-left: 1px solid var(--m-line, #ffffff18);
  background: transparent;
  color: var(--m-link, #9dc8ff);
  font: inherit;
  font-size: 12px;
  font-weight: 650;
}
.promo-entry button:disabled {
  opacity: 0.45;
}
.promo-success {
  margin: 0;
  color: var(--m-muted, #aab2be);
  font-size: 12px;
  line-height: 1.5;
}
.promo-success {
  color: #91d8b4;
}
.purchase-primary,
.purchase-secondary {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  min-height: 48px;
  padding: 12px 17px;
  border: 1px solid transparent;
  border-radius: 100px;
  font: inherit;
  font-size: 15px;
  font-weight: 600;
}
.purchase-primary {
  background: var(--m-action-surface, linear-gradient(120deg, #fff, #edf6ff));
  color: var(--m-action-ink, #172c42);
}
.purchase-primary:disabled,
.purchase-secondary:disabled {
  opacity: 0.48;
  cursor: wait;
}
.purchase-secondary {
  border-color: var(--m-line-strong, #ffffff1f);
  background: var(--m-highlight, #ffffff05);
  color: var(--m-text, #eef1f4);
}
.continue-button {
  width: 100%;
  margin-top: 2px;
}
.purchase-legal {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px 16px;
  margin-top: -3px;
}
.purchase-legal a {
  color: var(--m-muted, #aab2be);
  font-size: 11px;
  text-underline-offset: 3px;
}
.confirmation-card,
.order-result {
  display: grid;
  gap: 17px;
  padding: 20px;
  border: 1px solid var(--m-card-edge, #ffffff17);
  border-radius: 24px;
  background: var(--m-card-fill, #ffffff05);
}
.confirmation-heading {
  display: flex;
  align-items: center;
  gap: 11px;
}
.confirmation-heading h3 {
  margin: 0;
  font-size: 18px;
  font-weight: 620;
}
.confirmation-heading h3,
.order-result h3 {
  margin: 2px 0 0;
  font-size: 19px;
  letter-spacing: -0.02em;
}
.confirmation-mark,
.result-mark,
.order-notice-icon {
  display: grid;
  place-items: center;
  width: 42px;
  height: 42px;
  flex: none;
  border-radius: 14px;
  background: color-mix(in srgb, var(--m-link, #9dc8ff) 14%, transparent);
  color: var(--m-link, #9dc8ff);
}
.confirmation-lines {
  display: grid;
  gap: 0;
  margin: 0;
}
.confirmation-lines > div {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 0;
  border-bottom: 1px solid var(--m-line, #ffffff14);
}
.confirmation-lines dt {
  color: var(--m-muted, #aab2be);
  font-size: 12px;
}
.confirmation-lines dd {
  margin: 0;
  text-align: right;
  font-size: 12px;
  font-weight: 600;
  overflow-wrap: anywhere;
}
.confirmed-total,
.result-summary {
  display: flex;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
}
.confirmed-total {
  padding-top: 2px;
}
.confirmed-total span {
  font-size: 13px;
  color: var(--m-muted, #aab2be);
}
.confirmed-total strong {
  font-size: 24px;
  letter-spacing: -0.03em;
  font-variant-numeric: tabular-nums;
}
.confirmation-footnote,
.order-result > p {
  margin: 0;
  color: var(--m-muted, #aab2be);
  font-size: 12px;
  line-height: 1.55;
}
.confirmation-actions {
  display: grid;
  grid-template-columns: 1fr 1.3fr;
  gap: 8px;
}
.purchase-warning,
.purchase-error {
  margin: 0;
  padding: 12px;
  border: 1px solid #d8a86a44;
  border-radius: 13px;
  background: #d8a86a0b;
  color: #e7c38e;
  font-size: 12px;
  line-height: 1.5;
}
.purchase-error {
  display: flex;
  align-items: flex-start;
  gap: 9px;
  border-color: #df899544;
  background: #df89950b;
  color: #f0b5c1;
  overflow-wrap: anywhere;
}
.purchase-loading {
  display: grid;
  gap: 13px;
}
.loading-steps {
  display: flex;
  justify-content: flex-end;
  padding: 4px 8px;
  margin-bottom: 12px;
}
.loading-step {
  width: 28px;
  height: 33px;
  border-radius: 6px;
  background: var(--m-surface);
  transform: skewX(-10deg);
}
.loading-step + .loading-step {
  margin-left: -7px;
}
.loading-line,
.loading-button,
.loading-offer {
  height: 12px;
  border-radius: 8px;
  background: linear-gradient(90deg, #ffffff08, #ffffff18, #ffffff08);
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite;
}
.loading-line.short {
  width: 35%;
}
.loading-offer {
  height: 72px;
  border-radius: 16px;
}
.loading-button {
  height: 44px;
  margin-top: 4px;
}
.order-notice {
  display: grid;
  grid-template-columns: 42px minmax(0, 1fr);
  gap: 10px;
  padding: 14px;
  border: 1px solid var(--m-line, #ffffff17);
  border-radius: 18px;
  background: var(--m-glass, #ffffff05);
}
.order-notice-copy {
  min-width: 0;
}
.order-notice-copy strong {
  font-size: 14px;
}
.order-notice-copy p {
  margin: 5px 0;
  color: var(--m-muted, #aab2be);
  font-size: 12px;
  line-height: 1.45;
}
.order-summary {
  color: var(--m-text, #eef1f4);
  font-size: 11px;
  overflow-wrap: anywhere;
}
.order-actions {
  grid-column: 1/-1;
  display: grid;
  grid-template-columns: 1.2fr 1fr;
  gap: 8px;
}
.purchase-flow {
  --purchase-accent: #c5dc63;
  --purchase-ink: #17191d;
  --purchase-panel: #252a31;
  --purchase-shadow: #17191d;
  --purchase-success: #617b16;
  font-family: 'Manrope', Inter, system-ui, sans-serif;
}
.purchase-back:focus-visible,
.purchase-primary:focus-visible,
.purchase-secondary:focus-visible {
  outline: 3px solid var(--purchase-accent);
  outline-offset: 3px;
}
.purchase-step-header {
  display: grid;
  grid-template-columns: 1fr auto;
  align-items: center;
  min-height: 46px;
}
.purchase-step-header .purchase-back {
  grid-column: 1;
  grid-row: 1;
}
.purchase-stepper {
  grid-column: 2;
  grid-row: 1;
  padding: 4px 8px;
}
.purchase-stepper ol {
  display: flex;
  padding: 0;
  margin: 0;
  list-style: none;
}
.purchase-stepper li {
  position: relative;
  display: grid;
  place-items: center;
  width: 28px;
  height: 33px;
  border: 2px solid color-mix(in srgb, var(--purchase-accent) 45%, transparent);
  border-radius: 6px;
  background: var(--m-bg, #101216);
  color: color-mix(in srgb, var(--purchase-accent) 45%, var(--m-bg, #101216));
  transform: skewX(-10deg);
}
.purchase-stepper li + li {
  margin-left: -7px;
}
.purchase-stepper li:nth-child(1) {
  z-index: 1;
}
.purchase-stepper li:nth-child(2) {
  z-index: 2;
}
.purchase-stepper li:nth-child(3) {
  z-index: 1;
}
.purchase-stepper li > span:not(.sr-only) {
  font-size: 13px;
  font-weight: 750;
  transform: skewX(10deg);
}
.purchase-stepper li.is-current {
  z-index: 4;
  border-color: var(--purchase-accent);
  color: var(--purchase-accent);
}
.purchase-back {
  display: inline-flex;
  align-items: center;
  justify-self: start;
  gap: 8px;
  min-height: 44px;
  padding: 0;
  border: 0;
  background: transparent;
  color: var(--m-muted);
  font: inherit;
  font-size: 14px;
  font-weight: 700;
  cursor: pointer;
}
.purchase-back svg {
  color: var(--purchase-accent);
}
.offer-list {
  gap: 8px;
}
.offer-list legend {
  margin-bottom: 0;
  font-size: 12px;
  font-weight: 750;
}
.offer-option {
  display: grid;
  grid-template-columns: 22px minmax(0, 1fr) auto;
  align-items: center;
  gap: 10px;
  min-height: 76px;
  padding: 11px 13px;
  border: 1.5px solid var(--m-line-strong);
  border-radius: 14px;
  background: var(--m-surface);
  box-shadow: 0 2px 0
    color-mix(in srgb, var(--purchase-shadow) 40%, transparent);
}
.offer-option.is-selected {
  border-color: var(--purchase-ink);
  background: color-mix(in srgb, var(--purchase-accent) 9%, var(--m-surface));
}
.offer-option input {
  position: absolute;
  width: 1px;
  height: 1px;
  opacity: 0;
}
.offer-option:has(input:focus-visible) {
  outline: 2px solid var(--purchase-accent);
  outline-offset: 2px;
}
.offer-check {
  display: grid;
  place-items: center;
  width: 21px;
  height: 21px;
  border: 1.5px solid var(--m-line-strong);
  border-radius: 6px;
  color: transparent;
}
.offer-option.is-selected .offer-check {
  border-color: var(--purchase-accent);
  background: var(--purchase-accent);
  color: var(--purchase-ink);
}
.offer-copy {
  gap: 2px;
}
.offer-duration {
  font-family: 'Russo One', 'Manrope', Inter, sans-serif;
  font-size: 19px;
  font-weight: 400;
  line-height: 1.15;
  letter-spacing: -0.02em;
}
.offer-name,
.offer-included {
  color: var(--m-muted);
  font-size: 11px;
  line-height: 1.35;
}
.offer-included::before {
  color: var(--purchase-accent);
  content: '✓ ';
  font-weight: 800;
}
.offer-price {
  display: grid;
  gap: 1px;
  justify-items: end;
}
.offer-price strong {
  font-family: 'Russo One', 'Manrope', Inter, sans-serif;
  font-size: 24px;
  font-weight: 400;
  line-height: 1;
  white-space: nowrap;
}
.offer-price small {
  color: var(--m-muted);
  font-size: 10px;
}
.offer-description {
  margin: 0;
  font-size: 11px;
}
.quantity-panel {
  padding: 12px 13px;
  border: 1px solid var(--m-line-strong);
  border-radius: 14px;
  background: var(--m-surface);
}
.quantity-intro {
  margin: 0;
  color: var(--m-muted);
  font-size: 12px;
  line-height: 1.4;
}
.quantity-panel .quantity-row {
  min-height: 48px;
  margin: 4px 0 0;
  border-bottom: 0;
}
.quantity-row strong {
  font-size: 13px;
  font-weight: 750;
}
.quantity-row small {
  font-size: 11px;
}
.quantity-control {
  gap: 6px;
}
.quantity-control button {
  width: 36px;
  height: 36px;
  border-color: var(--m-line-strong);
  border-radius: 10px;
  background: var(--m-highlight);
}
.quantity-control button:enabled:hover {
  border-color: var(--purchase-accent);
  background: color-mix(in srgb, var(--purchase-accent) 14%, var(--m-surface));
}
.quantity-control output {
  min-width: 25px;
  font-family: 'Russo One', 'Manrope', Inter, sans-serif;
  font-size: 18px;
}
.quantity-breakdown {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 12px;
  padding-top: 8px;
  border-top: 1px solid var(--m-line);
  color: var(--m-muted);
  font-size: 11px;
  line-height: 1.4;
}
.quantity-breakdown strong {
  color: var(--m-text);
}
.quantity-breakdown small {
  flex-basis: 100%;
  font-size: 10px;
}
.purchase-estimate {
  display: grid;
  gap: 5px;
  padding-top: 9px;
  border-top: 1px solid var(--m-line);
  color: var(--m-muted);
  font-size: 11px;
}
.purchase-estimate > span {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}
.purchase-estimate strong {
  color: var(--m-text);
  font-size: 12px;
  white-space: nowrap;
}
.purchase-estimate small {
  color: var(--purchase-success);
  font-size: 10px;
}
.purchase-primary {
  min-height: 46px;
  padding: 10px 15px;
  border: 2px solid var(--purchase-ink);
  border-radius: 11px;
  background: var(--purchase-accent);
  color: var(--purchase-ink);
  box-shadow: 0 3px 0 var(--purchase-shadow);
  font-size: 14px;
  font-weight: 800;
}
.purchase-primary:active:not(:disabled) {
  transform: translateY(2px);
  box-shadow: 0 1px 0 var(--purchase-shadow);
}
.purchase-secondary {
  min-height: 44px;
  padding: 9px 13px;
  border: 1.5px solid var(--m-line-strong);
  border-radius: 11px;
  background: var(--m-surface);
  color: var(--m-text);
  font-size: 13px;
  font-weight: 750;
}
.confirmation-card {
  gap: 12px;
  padding: 15px;
  border-radius: 16px;
}
.confirmation-heading h3,
.order-result h3 {
  font-family: 'Russo One', 'Manrope', Inter, sans-serif;
  font-size: 17px;
  font-weight: 400;
  letter-spacing: -0.01em;
}
.confirmation-lines > div {
  padding: 7px 0;
}
.confirmation-lines dt,
.confirmation-lines dd {
  font-size: 11px;
}
.confirmed-total {
  padding-top: 0;
}
.confirmed-total strong {
  color: var(--m-text);
  font-family: 'Russo One', 'Manrope', Inter, sans-serif;
  font-size: 23px;
  font-weight: 400;
}
.promo-details summary {
  min-height: 36px;
  color: var(--m-text);
  font-size: 12px;
  font-weight: 700;
}
.promo-details summary svg,
.promo-entry button {
  color: var(--purchase-ink);
}
.promo-entry button {
  background: var(--purchase-accent);
}
.promo-success {
  color: var(--purchase-success);
}
.continue-button {
  min-height: 46px;
  margin-top: 0;
}
.purchase-flow.is-miniapp {
  padding: 0 12px 18px;
}
@media (max-width: 560px) {
  .purchase-stepper li small {
    font-size: 10px;
  }
  .offer-option {
    grid-template-columns: 20px minmax(0, 1fr) auto;
    gap: 8px;
    padding: 10px;
  }
  .offer-duration {
    font-size: 17px;
  }
  .offer-price strong {
    font-size: 21px;
  }
  .purchase-flow.is-miniapp {
    padding-inline: 12px;
  }
  .confirmation-actions {
    grid-template-columns: 1fr 1.25fr;
  }
}
@media (max-width: 380px) {
  .offer-option {
    grid-template-columns: 19px minmax(0, 1fr) auto;
    gap: 7px;
  }
  .offer-price strong {
    font-size: 19px;
  }
  .confirmation-card {
    padding: 13px;
  }
  .confirmation-actions {
    grid-template-columns: 1fr;
  }
}
:global(html[data-fusion-theme='dark']) .purchase-flow {
  --purchase-panel: #1d2229;
  --purchase-shadow: #08090b;
  --purchase-success: #b8d95b;
}
.order-technical {
  grid-column: 1/-1;
  color: var(--m-muted, #aab2be);
  font-size: 11px;
}
.order-technical summary {
  cursor: pointer;
}
.order-technical span {
  display: block;
  padding: 6px 0;
  overflow-wrap: anywhere;
}
.order-result {
  justify-items: center;
  text-align: center;
  padding: 22px 16px;
}
.order-result .result-mark {
  width: 50px;
  height: 50px;
  border-radius: 50%;
  background: #60c89818;
  color: #80d5ae;
}
.result-summary {
  width: 100%;
  padding: 12px 0;
  border-top: 1px solid var(--m-line, #ffffff16);
  border-bottom: 1px solid var(--m-line, #ffffff16);
  text-align: left;
  font-size: 12px;
}
.result-summary span {
  color: var(--m-muted, #aab2be);
}
.result-summary strong {
  white-space: nowrap;
}
.spin {
  animation: spin 1s linear infinite;
}
.sr-only {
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
@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}
@keyframes shimmer {
  to {
    background-position: -200% 0;
  }
}
@media (prefers-reduced-motion: reduce) {
  .spin,
  .loading-line,
  .loading-button,
  .loading-offer {
    animation: none;
  }
}
.purchase-flow {
  min-width: 0;
  max-width: 100%;
  overflow-x: clip;
}
.offer-option {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 10px;
  min-height: 72px;
  padding: 11px 13px;
  border: 2px solid transparent;
  border-radius: 16px;
  background: var(--purchase-panel);
  box-shadow: 4px 4px 0 var(--purchase-shadow);
}
.offer-option.is-selected {
  border-color: var(--purchase-accent);
  background: var(--purchase-panel);
}
.offer-option input {
  position: absolute;
  width: 1px;
  height: 1px;
  margin: 0;
  opacity: 0;
}
.offer-copy {
  min-width: 0;
}
.offer-duration {
  overflow-wrap: anywhere;
}
.offer-price strong {
  font-size: clamp(19px, 5vw, 25px);
}
.promo-details summary {
  list-style: none;
}
.promo-details summary::-webkit-details-marker {
  display: none;
}
.promo-chevron {
  margin-left: auto;
  transition: transform 160ms ease;
}
.promo-details[open] .promo-chevron {
  transform: rotate(180deg);
}
.confirmation-actions {
  display: block;
}
.confirmation-actions .purchase-primary {
  width: 100%;
}
@media (max-width: 560px) {
  .purchase-flow.is-miniapp {
    padding-inline: 8px;
  }
  .offer-option {
    grid-template-columns: minmax(0, 1fr) auto;
    gap: 8px;
    padding: 10px;
  }
  .confirmation-card {
    min-width: 0;
    padding: 13px;
  }
  .confirmation-lines > div {
    gap: 8px;
  }
  .confirmation-actions {
    display: block;
  }
}
@media (max-width: 380px) {
  .purchase-flow.is-miniapp {
    padding-inline: 8px;
  }
  .confirmation-card {
    padding: 14px;
  }
  .order-actions {
    grid-template-columns: 1fr;
  }
}
</style>
