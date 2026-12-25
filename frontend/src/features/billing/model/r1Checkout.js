import { formatDateTime } from '../../../shared/lib/format.js'

const unresolved = new Set([
  'creating',
  'unknown',
  'pending',
  'resolution_required',
  'paid',
  'access_pending',
])
const activeAttempts = new Set(['creating', 'unknown', 'pending'])
const states = new Set([
  'draft',
  ...unresolved,
  'paid',
  'access_pending',
  'purchased_scheduled',
  'fulfilled',
  'failed',
  'cancelled',
  'expired',
  'refunded',
])
const uuid = (v) =>
  typeof v === 'string' &&
  /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(v)
const fail = () => {
  throw new Error('invalid_owned_order')
}
export function ownedOrder(value, owner) {
  if (
    !value ||
    value.schema_version !== 1 ||
    value.owner_ref !== owner ||
    !uuid(value.id) ||
    !states.has(value.status) ||
    value.currency !== 'RUB' ||
    !Number.isSafeInteger(value.amount_minor) ||
    value.amount_minor <= 0 ||
    !Number.isSafeInteger(value.revision) ||
    value.revision <= 0 ||
    !/^[a-f0-9]{64}$/.test(value.purchased?.snapshot_hash) ||
    !Array.isArray(value.allowed_actions)
  )
    fail()
  if (
    value.attempt_state !== undefined &&
    !['creating', 'unknown', 'pending', 'terminal'].includes(
      value.attempt_state,
    )
  )
    fail()
  for (const interval of [
    value.allocation,
    value.purchased?.quoted_start && {
      start: value.purchased.quoted_start,
      end: value.purchased.quoted_end,
    },
  ]) {
    if (
      interval?.start &&
      (!Number.isFinite(Date.parse(interval.start)) ||
        !Number.isFinite(Date.parse(interval.end)) ||
        Date.parse(interval.end) <= Date.parse(interval.start))
    )
      fail()
  }
  if (
    value.status === 'purchased_scheduled' &&
    (!value.allocation?.start ||
      !value.allocation?.end ||
      !Number.isSafeInteger(value.purchased.devices) ||
      value.purchased.devices < 1)
  )
    fail()
  return value
}
export function isUnresolvedOrder(order) {
  return (
    unresolved.has(order?.status) ||
    (order?.status === 'expired' && activeAttempts.has(order?.attempt_state))
  )
}
export function canPay(order, uncertain = false) {
  return (
    !uncertain &&
    order?.status === 'draft' &&
    order.allowed_actions.includes('pay')
  )
}
export function resumeURL(order) {
  if (
    order?.status !== 'pending' ||
    order.superseded ||
    (order.invoice_expires_at &&
      Date.parse(order.invoice_expires_at) <= Date.now()) ||
    !order.allowed_actions.includes('resume')
  )
    return null
  try {
    const u = new URL(order.payment_url)
    return u.protocol === 'https:' &&
      !u.username &&
      !u.password &&
      !/[\r\n]/.test(order.payment_url)
      ? u.href
      : null
  } catch {
    return null
  }
}
export function minorMoney(minor) {
  if (!Number.isSafeInteger(minor) || minor < 0) return '—'
  return `${Math.floor(minor / 100)},${String(minor % 100).padStart(2, '0')} ₽`
}
const dateTime = formatDateTime
export function orderMessage(order) {
  if (!order) return ''
  if (order.status === 'purchased_scheduled')
    return `Покупка учтена и запланирована: ${dateTime(order.allocation.start)} — ${dateTime(order.allocation.end)}. Будущий лимит: ${order.purchased.devices} устройств. Текущие условия сохраняются.`
  if (['creating', 'unknown', 'resolution_required'].includes(order.status))
    return 'Результат уточняется. Повторно не оплачивайте.'
  if (['paid', 'access_pending'].includes(order.status))
    return 'Оплата учтена. Доступ подготавливается. Повторно платить не нужно.'
  if (order.status === 'fulfilled')
    return order.access_state === 'ready'
      ? 'Покупка выполнена, доступ готов.'
      : 'Покупка учтена. Проверяем готовность доступа.'
  if (order.kind === 'device_extension' && order.purchased.quoted_end)
    return `Допместа до ${dateTime(order.purchased.quoted_end)}; новый срок подписки не добавляется.`
  return order.status === 'pending'
    ? 'Ожидаем оплату по существующему счёту.'
    : order.status === 'draft'
      ? 'Проверьте рассчитанную сервером цену и подтвердите оплату.'
      : 'Заказ завершён. Новую покупку можно выбрать отдельно.'
}

export function orderStatusLabel(order) {
  if (order?.status === 'expired' && order?.attempt_state === 'pending')
    return 'У провайдера ещё ожидается оплата'
  if (
    order?.status === 'resolution_required' &&
    activeAttempts.has(order?.attempt_state)
  )
    return 'Не оплачивайте: проверяем счёт у провайдера'
  const labels = {
    draft: 'Черновик',
    creating: 'Создаём счёт',
    unknown: 'Результат уточняется — не оплачивайте повторно',
    resolution_required: 'Нужна проверка операции',
    pending: 'Ожидает оплату',
    paid: 'Оплачено',
    access_pending: 'Доступ подготавливается',
    purchased_scheduled: 'Запланировано',
    fulfilled: 'Выполнено',
    failed: 'Не оплачено',
    cancelled: 'Отменено',
    expired: 'Истёк',
    refunded: 'Возврат оформлен',
  }
  return labels[order?.status] || 'Статус недоступен'
}
const paymentUnavailable =
  'Не удалось проверить оплату. Счёт не изменён. Повторите проверку позже.'
const checkoutErrors = {
  selection_changed:
    'Условия заказа изменились. Закройте подтверждение, чтобы обновить расчёт.',
  discount_unavailable:
    'Скидка для этой покупки недоступна. Закройте подтверждение, чтобы обновить расчёт.',
  provider_rejected:
    'Платёжная система отклонила создание счёта. Можно выбрать другой способ оплаты или повторить подтверждение.',
  checkout_in_progress:
    'Другой счёт ещё создаётся. Через несколько секунд можно повторить подтверждение.',
  active_purchase_requires_resolution:
    'У вас уже есть счёт, который провайдер ещё не закрыл. Новый счёт пока создать нельзя. Проверьте статус существующего счёта или дождитесь его закрытия.',
  payment_unavailable: paymentUnavailable,
  payment_check_unavailable: paymentUnavailable,
  payment_check_rate_limited:
    'Слишком часто проверяем оплату. Подождите немного и повторите.',
  below_psp_minimum:
    'Стоимость допместа за оставшийся срок ниже минимальной суммы счёта Platega (1 ₽). Текущие условия подписки не позволяют выставить этот счёт.',
  verified_email_required:
    'Для счёта Platega нужен подтверждённый email. Привяжите его в Профиле, затем выберите новую покупку. Счёт не создан, списания не было.',
  payment_not_sent:
    'Этот заказ не отправлялся в Platega. Выберите новую покупку, чтобы безопасно повторить попытку.',
}

// Both shells use this same controller. Ports are authenticated canonical APIs,
// never legacy transaction IDs, client pricing or automatic invoice abandonment.
export function createR1Checkout(api, state) {
  let owner = '',
    generation = 0
  const current = (v) => generation === v
  function bind(id) {
    owner = String(id || '')
    generation++
    Object.assign(state, {
      options: null,
      order: null,
      preview: null,
      promoGrantRef: '',
      history: [],
      busy: false,
      error: '',
      errorCode: '',
      uncertain: false,
    })
  }
  async function operation(
    run,
    message = 'Операция временно недоступна. Если уже оплатили, повторно не платите.',
  ) {
    if (!owner || state.busy) return false
    const version = generation
    state.busy = true
    state.error = ''
    state.errorCode = ''
    try {
      await run(version)
      return current(version)
    } catch (err) {
      if (current(version)) {
        state.errorCode = err?.code || ''
        state.error = Object.hasOwn(checkoutErrors, state.errorCode)
          ? checkoutErrors[state.errorCode]
          : message
      }
      return false
    } finally {
      if (current(version)) state.busy = false
    }
  }
  function accept(value, version) {
    const result = ownedOrder(value, owner)
    if (current(version)) {
      state.order = result
      state.uncertain = false
    }
    return result
  }
  async function estimate(selection, grant = '') {
    return operation(async (v) => {
      const value = await api.preview(
        {
          ...selection,
          schema_version: 1,
          owner_ref: owner,
          currency: 'RUB',
          revision: Number(state.options?.conditions?.revision),
        },
        grant,
      )
      if (
        value?.schema_version !== 1 ||
        value.owner_ref !== owner ||
        !['ordinary_period', 'device_extension'].includes(value.kind) ||
        !Number.isSafeInteger(value.amount_minor) ||
        value.amount_minor <= 0 ||
        !Number.isSafeInteger(value.base_amount_minor) ||
        value.base_amount_minor < 0 ||
        !Number.isSafeInteger(value.extra_devices_amount_minor) ||
        value.extra_devices_amount_minor < 0 ||
        value.base_amount_minor + value.extra_devices_amount_minor !==
          value.amount_minor ||
        value.currency !== 'RUB' ||
        !Number.isSafeInteger(value.revision) ||
        value.revision < 1
      )
        fail()
      if (current(v)) {
        state.preview = value
        state.order = null
      }
    }, 'Не удалось рассчитать стоимость. Проверьте выбор и повторите попытку.')
  }
  async function load({ includeHistory = true } = {}) {
    return operation(async (v) => {
      const [options, history] = await Promise.all([
        api.options(),
        includeHistory ? api.history() : [],
      ])
      if (!current(v)) return
      if (
        options.schema_version !== 1 ||
        options.owner_ref !== owner ||
        !/^\d+$/.test(options.conditions.revision) ||
        !Number.isSafeInteger(Number(options.conditions.revision))
      )
        fail()
      const orders = history.map((o) => ownedOrder(o, owner))
      state.options = options
      state.history = orders
      if (!state.order)
        state.order =
          orders.find(
            (order) => !order.superseded && isUnresolvedOrder(order),
          ) || null
    })
  }
  async function select(selection, grant = '') {
    return operation(async (v) => {
      if (state.uncertain || isUnresolvedOrder(state.order))
        throw new Error('resolve_existing_order')
      const value = await api.quote(
        {
          ...selection,
          schema_version: 1,
          owner_ref: owner,
          currency: 'RUB',
          revision: Number(state.options.conditions.revision),
        },
        grant,
      )
      if (current(v)) accept(value, v)
    })
  }
  async function confirmSubscription(intent) {
    return operation(async (v) => {
      const { selection, grant } = intent
      const quote = ownedOrder(await api.quote(selection, grant, intent), owner)
      if (!current(v)) return
      if (
        quote.kind !== 'ordinary_period' ||
        quote.amount_minor !== intent.amount ||
        quote.payment_method !== intent.method ||
        quote.purchased.offer_id !== selection.product_ref ||
        quote.purchased.devices !== selection.quantity
      )
        fail()
      accept(quote, v)
      if (!canPay(quote)) return
      try {
        accept(await api.open(quote.id, quote.purchased.snapshot_hash), v)
      } catch (error) {
        try {
          const order = ownedOrder(await api.read(quote.id), owner)
          if (current(v) && order.status !== 'draft') {
            accept(order, v)
            return
          }
        } catch {
          // A retry uses the same intent even when the authoritative read fails.
        }
        throw error
      }
    }, 'Не удалось подготовить счёт. Повторите подтверждение.')
  }
  async function refresh(id = state.order?.id, { verify = true } = {}) {
    return operation(async (v) => {
      if (id) {
        const value =
          verify && api.check ? await api.check(id) : await api.read(id)
        if (current(v)) accept(value, v)
      }
    })
  }
  async function pay() {
    if (
      !canPay(state.order, state.uncertain) ||
      !state.options?.payments_available
    )
      return false
    return operation(async (v) => {
      const id = state.order.id,
        hash = state.order.purchased.snapshot_hash
      const fresh = await api.read(id)
      if (!current(v)) return
      accept(fresh, v)
      if (!canPay(fresh) || fresh.purchased.snapshot_hash !== hash) return
      state.uncertain = true
      try {
        const value = await api.open(id, hash)
        if (current(v)) accept(value, v)
      } catch (err) {
        // A provider reply may be lost after the invoice was committed. An
        // authoritative read must surface the saved state instead of showing a
        // generic checkout failure for an already-created invoice.
        try {
          const value = await api.read(id)
          const observed = current(v) ? accept(value, v) : null
          if (observed && observed.status !== 'draft') return
        } catch {
          // No authoritative state: preserve the error and fail closed.
        }
        throw err
      }
    })
  }
  async function newPurchase() {
    if (state.busy || state.uncertain || isUnresolvedOrder(state.order))
      return false
    return operation(async (v) => {
      const options = await api.options()
      if (!current(v)) return
      if (options.schema_version !== 1 || options.owner_ref !== owner) fail()
      state.options = options
      state.promoGrantRef = ''
      state.order = null
    })
  }
  async function applyPromo(code) {
    if (
      typeof code !== 'string' ||
      !code.trim() ||
      code.trim().length > 64 ||
      state.order ||
      state.uncertain
    )
      return false
    return operation(async (v) => {
      const result = await api.promo(code.trim())
      if (!current(v)) return
      if (
        result?.success !== true ||
        !['discount', 'days'].includes(result.type) ||
        !Number.isSafeInteger(result.value) ||
        result.value <= 0 ||
        (result.type === 'discount' && result.value > 100)
      )
        fail()
      const options = await api.options()
      if (!current(v)) return
      if (
        options.schema_version !== 1 ||
        options.owner_ref !== owner ||
        !/^\d+$/.test(options.conditions.revision) ||
        !Number.isSafeInteger(Number(options.conditions.revision))
      )
        fail()
      state.options = options
      state.promoType = result.type
      state.promoGrantRef =
        result.type === 'discount'
          ? result.grant_ref ||
            options.discounts?.find((item) => item.percent === result.value)
              ?.ref ||
            ''
          : ''
    }, 'Не удалось применить промокод. Проверьте код или обновите условия.')
  }
  return {
    bind,
    load,
    estimate,
    select,
    confirmSubscription,
    refresh,
    pay,
    newPurchase,
    applyPromo,
  }
}

// Server capabilities may restrict the owner launch cap further.
export function purchaseQuantityMaximum(options, kind) {
  const cap = options?.maximum_devices
  // Interactive estimate uses the product's hard UI bound even when payment
  // quote policy is unavailable. The server rechecks configured limits before
  // a payable draft can be created.
  const maximum = Number.isSafeInteger(cap) && cap >= 1 ? Math.min(10, cap) : 10
  if (kind !== 'device_extension') return maximum
  const current = options?.conditions?.current?.devices
  if (!Number.isSafeInteger(current) || current < 1) return 0
  return Math.max(0, maximum - current)
}
