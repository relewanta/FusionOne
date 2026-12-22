<template>
  <section
    class="purchase-flow"
    :class="{ 'is-embedded': embedded, 'is-miniapp': channel === 'miniapp' }"
    aria-label="Покупка и продление подписки"
  >
    <header
      v-if="!(channel === 'miniapp' && embedded)"
      class="purchase-heading"
    >
      <div>
        <h2>{{ heading }}</h2>
      </div>
      <button
        v-if="state.history?.length"
        class="history-link"
        type="button"
        @click="historyOpen = true"
      >
        История
      </button>
    </header>

    <div
      v-if="!state.options && !state.error"
      class="purchase-loading"
      role="status"
      aria-busy="true"
    >
      <span class="loading-line"></span><span class="loading-line short"></span
      ><span class="loading-button"></span>
      <span class="sr-only">Загружаем доступные варианты</span>
    </div>

    <div v-if="state.error" class="purchase-error" role="alert">
      <AppIcon name="alert" :size="18" /><span>{{ state.error }}</span>
    </div>

    <button
      v-if="!state.options"
      class="purchase-primary"
      type="button"
      :disabled="state.busy"
      @click="controller.load"
    >
      {{ state.busy ? 'Загружаем…' : 'Повторить загрузку' }}
    </button>

    <template v-if="state.options">
      <section
        v-if="unresolvedOrder"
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
        v-else-if="state.order?.status === 'draft' || flowStep === 'confirm'"
      >
        <section class="confirmation-card" aria-labelledby="confirm-title">
          <div class="confirmation-heading">
            <h3 id="confirm-title">Проверьте заказ</h3>
          </div>
          <dl class="confirmation-lines">
            <div>
              <dt>{{ orderKindLabel(state.order || state.preview) }}</dt>
              <dd>{{ orderProductLabel }}</dd>
            </div>
            <div
              v-if="
                (state.order?.kind === 'device_extension' &&
                  state.order.purchased.extra_devices) ||
                (state.preview?.kind === 'device_extension' &&
                  state.preview.quantity)
              "
            >
              <dt>Добавлено мест</dt>
              <dd>
                {{
                  state.order?.purchased?.extra_devices ||
                  state.preview?.quantity
                }}
                {{
                  deviceWord(
                    state.order?.purchased?.extra_devices ||
                      state.preview?.quantity,
                  )
                }}
              </dd>
            </div>
            <div v-if="quotePeriod">
              <dt>Период</dt>
              <dd>{{ quotePeriod }}</dd>
            </div>
          </dl>
          <div class="confirmed-total">
            <span>Итого к оплате</span
            ><strong>{{
              minorMoney(
                state.order?.amount_minor ?? state.preview?.amount_minor,
              )
            }}</strong>
          </div>
          <p
            v-if="state.options.payments_available"
            class="confirmation-footnote"
          >
            Оплата откроется на защищённой странице.
          </p>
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
          <div class="confirmation-actions">
            <button
              class="purchase-secondary"
              type="button"
              :disabled="state.busy || blocked"
              @click="editSelection"
            >
              Изменить выбор
            </button>
            <button
              class="purchase-primary"
              type="button"
              :disabled="
                state.busy ||
                blocked ||
                !state.options.payments_available ||
                (state.order && !canPay(state.order, state.uncertain))
              "
              @click="createInvoice"
            >
              {{ state.busy ? 'Готовим счёт…' : 'Перейти к оплате' }}
            </button>
          </div>
        </section>
      </template>

      <template
        v-else-if="state.order && !['draft'].includes(state.order.status)"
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

      <template v-else>
        <form class="selection-form" @submit.prevent="preview">
          <fieldset
            v-if="availableKinds.length > 1"
            class="product-types"
            :disabled="state.busy || blocked"
          >
            <legend>Что вам нужно?</legend>
            <button
              v-if="state.options.offers.length"
              type="button"
              :aria-pressed="kind === 'ordinary_period'"
              @click="chooseKind('ordinary_period')"
            >
              <AppIcon name="calendar" :size="18" />Подписка
            </button>
            <button
              v-if="state.options.conditions.current?.source_kind === 'paid'"
              type="button"
              :aria-pressed="kind === 'device_extension'"
              @click="chooseKind('device_extension')"
            >
              <AppIcon name="devices" :size="18" />Место для устройства
            </button>
            <button
              v-if="state.options.packages.length"
              type="button"
              :aria-pressed="kind === 'bypass_pack'"
              @click="chooseKind('bypass_pack')"
            >
              <AppIcon name="shield" :size="18" />Обходной трафик
            </button>
          </fieldset>

          <fieldset
            v-if="kind === 'ordinary_period'"
            class="offer-list"
            :disabled="state.busy || blocked"
          >
            <legend>Срок и устройства</legend>
            <label
              v-for="offer in state.options.offers"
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
              <span class="offer-copy"
                ><strong>{{
                  offer.name || periodLabel(offer.duration_days)
                }}</strong
                ><small
                  >{{ periodLabel(offer.duration_days) }} ·
                  {{ offer.included_devices }}
                  {{ deviceWord(offer.included_devices) }}</small
                ></span
              >
              <span class="offer-price">{{
                minorMoney(offer.base_minor)
              }}</span>
            </label>
            <p v-if="selectedOffer?.description" class="offer-description">
              {{ selectedOffer.description }}
            </p>
          </fieldset>

          <fieldset
            v-if="kind === 'bypass_pack'"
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
                ><strong>{{
                  pack.name || trafficLabel(pack.bytes || pack.traffic_bytes)
                }}</strong
                ><small>Для серверов «Обход»</small></span
              >
              <span class="offer-price">{{
                minorMoney(pack.price_minor)
              }}</span>
            </label>
          </fieldset>

          <div v-if="kind !== 'bypass_pack'" class="quantity-row">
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

          <details class="promo-details">
            <summary><AppIcon name="tag" :size="16" />Есть промокод?</summary>
            <div class="promo-entry">
              <label for="purchase-promo">Промокод</label>
              <div>
                <input
                  id="purchase-promo"
                  v-model="promoCode"
                  autocomplete="off"
                  autocapitalize="characters"
                  maxlength="64"
                  :disabled="state.busy || blocked"
                  placeholder="Введите код"
                  @keydown.enter.prevent="activatePromo"
                /><button
                  type="button"
                  :disabled="state.busy || blocked || !promoCode.trim()"
                  @click="activatePromo"
                >
                  Применить
                </button>
              </div>
              <p v-if="promoApplied" role="status" class="promo-success">
                Промокод применён. Пересчитаем цену перед оплатой.
              </p>
            </div>
          </details>

          <label
            v-if="kind === 'ordinary_period' && state.options.discounts.length"
            class="grant-select"
            >Дополнительная скидка<select
              v-model="grant"
              :disabled="state.busy || blocked"
            >
              <option value="">Без скидки</option>
              <option
                v-for="item in state.options.discounts"
                :key="item.ref"
                :value="item.ref"
              >
                {{ item.percent }}%
              </option>
            </select></label
          >

          <p v-if="kind === 'device_extension'" class="selection-note">
            Оплата только за оставшуюся часть текущего срока.
          </p>
          <p
            v-else-if="
              kind === 'ordinary_period' &&
              selectedOffer &&
              state.options.conditions.current?.source_kind === 'paid'
            "
            class="selection-note"
          >
            При продлении новый срок добавится к оставшемуся.
          </p>

          <button
            class="purchase-primary continue-button"
            type="submit"
            :disabled="state.busy || blocked || !product || maximum < minimum"
          >
            {{ state.busy ? 'Считаем стоимость…' : 'Продолжить' }}
          </button>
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
        </form>
      </template>
    </template>

    <BottomSheet
      v-model="historyOpen"
      title="История покупок"
      subtitle="Счета и покупки этого аккаунта"
      :contained="true"
    >
      <div v-if="!state.history?.length" class="history-empty">
        <AppIcon name="receipt" :size="22" />
        <p>Покупок пока нет</p>
      </div>
      <ol v-else class="history-list">
        <li v-for="item in state.history" :key="item.id">
          <div>
            <strong>{{ item.label || orderKindLabel(item) }}</strong><small>{{
              dateTime(item.created_at)
            }}</small>
          </div>
          <span
            ><strong>{{ minorMoney(item.amount_minor) }}</strong
            ><small>{{ orderStatusLabel(item) }}</small></span
          >
        </li>
      </ol>
    </BottomSheet>
  </section>
</template>

<script setup>
import { computed, reactive, ref, watch } from 'vue'
import AppIcon from '@/miniapp/components/AppIcon.vue'
import BottomSheet from '@/miniapp/components/BottomSheet.vue'
import { loadPublicLegalMetadata } from '@/features/legal/composables/publicLegal'
import {
  purchaseQuantityMaximum,
  canPay,
  resumeURL,
  minorMoney,
  orderMessage,
  orderStatusLabel,
} from '../model/r1Checkout'
import { useR1Checkout } from '../composables/useR1Checkout'
import { resumeOrder } from '../model/orderReturn'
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
const state = reactive({})
const controller = useR1Checkout(() => props.channel, state)
const publicConfig = ref(null)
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
  flowStep = ref('select'),
  historyOpen = ref(false)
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
const purchasedOffer = computed(
  () =>
    state.options?.offers.find(
      (offer) => offer.id === state.order?.purchased?.offer_id,
    ) || selectedOffer.value,
)
const minimum = computed(() =>
  kind.value === 'device_extension'
    ? 1
    : selectedOffer.value?.included_devices || 1,
)
const blocked = computed(
  () =>
    state.uncertain ||
    [
      'creating',
      'unknown',
      'pending',
      'resolution_required',
      'paid',
      'access_pending',
    ].includes(state.order?.status),
)
const unresolvedOrder = computed(() => blocked.value && Boolean(state.order))
const heading = computed(() =>
  flowStep.value === 'confirm'
    ? 'Проверьте заказ'
    : kind.value === 'device_extension'
      ? 'Добавить место'
      : kind.value === 'bypass_pack'
        ? 'Обходной трафик'
        : state.options?.conditions.current?.source_kind === 'paid'
          ? 'Продлить подписку'
          : 'Оформить подписку',
)
const quantityHelp = computed(() =>
  kind.value === 'device_extension'
    ? `Сейчас ${state.options?.conditions.current?.devices || 0} мест · добавьте ещё`
    : `${selectedOffer.value?.included_devices || 0} ${deviceWord(selectedOffer.value?.included_devices || 0)} включено`,
)
const orderIcon = computed(() =>
  ['paid', 'access_pending'].includes(state.order?.status)
    ? 'spinner'
    : state.order?.status === 'pending'
      ? 'credit-card'
      : 'clock',
)
const orderTitle = computed(() =>
  state.order?.status === 'pending'
    ? 'Счёт готов'
    : ['paid', 'access_pending'].includes(state.order?.status)
      ? 'Платёж получен'
      : 'Проверяем платёж',
)
const orderDescription = computed(() =>
  state.order?.status === 'pending'
    ? 'Оплатите существующий счёт. Повторно оформлять покупку не нужно.'
    : state.order?.status === 'paid' || state.order?.status === 'access_pending'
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
const quotePeriod = computed(() => {
  const start = state.order?.purchased?.quoted_start,
    end = state.order?.purchased?.quoted_end
  return start && end
    ? `${formatDate(start)} — ${formatDate(end)}`
    : state.order?.allocation?.start && state.order?.allocation?.end
      ? `${formatDate(state.order.allocation.start)} — ${formatDate(state.order.allocation.end)}`
      : state.preview?.kind === 'ordinary_period' && selectedOffer.value
        ? periodLabel(selectedOffer.value.duration_days)
        : ''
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
function chooseKind(value) {
  if (blocked.value) return
  state.preview = null
  kind.value = value
  product.value = ''
  grant.value = ''
  promoApplied.value = false
  promoCode.value = ''
  if (value === 'ordinary_period') selectOffer(state.options.offers[0])
  else if (value === 'bypass_pack')
    product.value = state.options.packages[0]?.id || ''
  else if (value === 'device_extension') {
    product.value = state.options.conditions.current?.id || ''
    quantity.value = 1
  }
}
function selectOffer(offer) {
  if (!offer) return
  quantity.value = Math.min(
    maximum.value || 10,
    Math.max(
      Number(offer.included_devices) || 1,
      Number(state.options.conditions.current?.devices) || 1,
    ),
  )
}
async function activatePromo() {
  if (await controller.applyPromo(promoCode.value)) {
    promoCode.value = ''
    promoApplied.value = true
    grant.value = state.promoGrantRef || ''
  }
}
async function preview() {
  if (!product.value) return
  flowStep.value = 'select'
  const success = await controller.estimate(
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
  if (success && state.preview) flowStep.value = 'confirm'
}
async function createInvoice() {
  if (!state.options?.payments_available) return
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
  if (state.order) {
    if (await controller.newPurchase()) flowStep.value = 'select'
  } else {
    state.preview = null
    flowStep.value = 'select'
  }
}
async function startNew() {
  await controller.newPurchase()
  state.preview = null
  flowStep.value = 'select'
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
watch(
  [() => props.owner, () => props.orderId],
  async ([owner]) => {
    controller.bind(owner)
    kind.value = [
      'ordinary_period',
      'device_extension',
      'bypass_pack',
    ].includes(props.initialKind)
      ? props.initialKind
      : 'ordinary_period'
    flowStep.value = 'select'
    product.value = ''
    promoCode.value = ''
    promoApplied.value = false
    grant.value = ''
    if (!owner) return
    await controller.load()
    if (publicConfig.value === null) {
      try {
        publicConfig.value = await loadPublicLegalMetadata()
      } catch {
        publicConfig.value = {}
      }
    }
    if (state.options) {
      if (!availableKinds.value.includes(kind.value))
        kind.value = availableKinds.value[0] || 'ordinary_period'
      if (kind.value === 'ordinary_period') {
        product.value = state.options.offers[0]?.id || ''
        selectOffer(state.options.offers[0])
      } else if (kind.value === 'bypass_pack')
        product.value = state.options.packages[0]?.id || ''
      else if (kind.value === 'device_extension') {
        product.value = state.options.conditions.current?.id || ''
        quantity.value = 1
      }
    }
    if (props.initialKind !== 'ordinary_period' && !blocked.value)
      state.order = null
    const id = resumeOrder(props.orderId)
    if (id) await controller.refresh(id)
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
.history-link {
  min-height: 40px;
  padding: 8px 11px;
  border: 1px solid var(--m-line, #ffffff18);
  border-radius: 100px;
  background: var(--m-highlight, #ffffff05);
  color: var(--m-text, #edf2f7);
  font: inherit;
  font-size: 12px;
  white-space: nowrap;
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
.promo-entry label,
.grant-select {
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
.promo-success,
.selection-note {
  margin: 0;
  color: var(--m-muted, #aab2be);
  font-size: 12px;
  line-height: 1.5;
}
.promo-success {
  color: #91d8b4;
}
.grant-select {
  display: grid;
  gap: 6px;
}
.grant-select select {
  min-height: 44px;
  padding: 8px 11px;
  border: 1px solid var(--m-line-strong, #ffffff20);
  border-radius: 12px;
  background: var(--m-surface, #1b1d22);
  color: var(--m-text, #f1f3f6);
  font: inherit;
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
  gap: 9px;
  padding: 15px;
  border: 1px solid var(--m-line, #ffffff16);
  border-radius: 17px;
}
.loading-line,
.loading-button {
  height: 12px;
  border-radius: 8px;
  background: linear-gradient(90deg, #ffffff08, #ffffff18, #ffffff08);
  background-size: 200% 100%;
  animation: shimmer 1.4s infinite;
}
.loading-line.short {
  width: 56%;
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
.history-empty {
  display: grid;
  justify-items: center;
  gap: 8px;
  padding: 28px 10px;
  color: var(--m-muted, #aab2be);
}
.history-empty p {
  margin: 0;
  font-size: 13px;
}
.history-list {
  display: grid;
  gap: 0;
  padding: 0;
  margin: 0;
  list-style: none;
}
.history-list li {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 13px 0;
  border-bottom: 1px solid var(--m-line, #ffffff16);
}
.history-list li > div,
.history-list li > span {
  display: grid;
  gap: 5px;
  min-width: 0;
}
.history-list li > div {
  flex: 1;
}
.history-list li strong {
  font-size: 12px;
  overflow-wrap: anywhere;
}
.history-list li small {
  font-size: 10px;
  color: var(--m-muted, #aab2be);
}
.history-list li > span {
  text-align: right;
}
.history-list li > span > strong {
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
  .loading-button {
    animation: none;
  }
}
@media (max-width: 380px) {
  .purchase-flow.is-miniapp {
    padding-inline: 18px;
  }
  .offer-option {
    gap: 8px;
    padding: 10px;
  }
  .offer-price {
    font-size: 12px;
  }
  .confirmation-card {
    padding: 14px;
  }
  .confirmation-actions {
    grid-template-columns: 1fr;
  }
  .order-actions {
    grid-template-columns: 1fr;
  }
}
</style>
