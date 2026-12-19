import { ref } from 'vue'
import { userApi } from '@/api'
function openPayment(url) {
  if (window.Telegram?.WebApp?.openLink) window.Telegram.WebApp.openLink(url)
  else window.location.assign(url)
}

const order = ref(null),
  error = ref(''),
  busy = ref(false),
  detailsOpen = ref(false),
  checking = ref(false)
let owner = '',
  generation = 0,
  mutation = 0,
  activeCheck = null
const key = () => 'fusion:checkout:' + owner
const terminal = (status) =>
  ['fulfilled', 'failed', 'expired', 'cancelled', 'canceled'].includes(status)
const settled = (status) =>
  ['paid', 'provisioning', 'fulfilled'].includes(status)
export function useCheckout() {
  function bind(id) {
    if (owner === String(id || '')) return
    mutation++
    busy.value = false
    owner = String(id || '')
    generation++
    activeCheck = null
    checking.value = false
    order.value = null
    error.value = ''
    detailsOpen.value = false
    if (!owner) return
    try {
      const saved = JSON.parse(localStorage.getItem(key()))
      if (
        saved?.id &&
        saved.created > Date.now() - 7 * 86400000 &&
        saved.owner === owner &&
        new URL(saved.url).protocol === 'https:'
      )
        order.value = saved
    } catch {
      /* In-memory tracking works when storage is unavailable. */
    }
  }
  function save() {
    try {
      if (owner && order.value)
        localStorage.setItem(key(), JSON.stringify(order.value))
    } catch {
      /* Optional persistence. */
    }
  }
  function clear() {
    mutation++
    busy.value = false
    try {
      localStorage.removeItem(key())
    } catch {
      /* Optional persistence. */
    }
    order.value = null
    error.value = ''
    detailsOpen.value = false
    generation++
    activeCheck = null
    checking.value = false
  }
  function check() {
    if (!order.value?.id) return Promise.resolve(null)
    const version = generation,
      id = order.value.id
    if (activeCheck?.version === version && activeCheck.id === id)
      return activeCheck.promise
    const request = { version, id, promise: null }
    activeCheck = request
    checking.value = true
    request.promise = (async () => {
      try {
        const { data } = await userApi.getPayment(id)
        if (version !== generation || order.value?.id !== id) return null
        const amount = Number(data.amount)
        order.value = {
          ...order.value,
          status: data.status,
          kind: data.kind || order.value.kind,
          ...(data.amount != null && Number.isFinite(amount) ? { amount } : {}),
        }
        error.value = ''
        save()
        return data
      } catch {
        if (version === generation)
          error.value =
            'Проверка временно недоступна. Если уже оплатили, не оплачивайте повторно.'
        return null
      } finally {
        if (activeCheck === request) {
          activeCheck = null
          checking.value = false
        }
      }
    })()
    return request.promise
  }
  async function createOrder(create, label, context, version) {
    const { data } = await create()
    const url = new URL(data.payment_url || data.PayURL || data.pay_url)
    if (url.protocol !== 'https:')
      throw new Error('Не удалось открыть страницу оплаты')
    if (version !== generation) return false
    const id = data.id || data.TransactionID || data.transaction_id
    const rawAmount = data.amount_minor != null
      ? Number(data.amount_minor) / 100
      : data.FinalPrice ?? data.Price ?? data.price ?? data.amount
    const amount = rawAmount == null ? null : Number(rawAmount)
    generation++
    activeCheck = null
    checking.value = false
    order.value = {
      id,
      owner,
      label,
      kind: context.kind || 'subscription',
      renewal: Boolean(context.renewal),
      purchaseKey: context.purchaseKey || '',
      paymentLabel: context.paymentLabel || label,
      amount: Number.isFinite(amount) ? amount : null,
      url: url.href,
      status: id ? 'pending' : 'unknown',
      created: Date.now(),
    }
    error.value = ''
    save()
    detailsOpen.value = false
    openPayment(url.href)
    return true
  }
  async function start(create, label, context = {}) {
    if (busy.value) return false
    const mutationId = ++mutation
    busy.value = true
    const version = generation
    try {
      if (order.value && !terminal(order.value.status)) {
        const current = order.value.id
        const data = await check()
        if (version !== generation || order.value?.id !== current) return false
        if (!data) {
          error.value ||=
            'Не удалось проверить предыдущую оплату. Повторно платить не нужно.'
          detailsOpen.value = true
          return false
        }
        if (settled(data.status)) {
          detailsOpen.value = true
          return false
        }
        if (!terminal(data.status)) {
          // Reuse only an explicitly identical choice, including its displayed
          // price. Labels alone cannot identify a tariff or its device count.
          if (
            data.status === 'pending' &&
            context.purchaseKey &&
            context.purchaseKey === order.value.purchaseKey &&
            context.kind === order.value.kind &&
            data.amount != null &&
            Number.isFinite(context.amount) &&
            order.value.amount === context.amount
          ) {
            openPayment(order.value.url)
            return true
          }
          // A server-side provider check replaces the old unpaid checkbox.
          // A confirmed payment stops here; no second invoice is created.
          // R1 keeps each provider attempt attached to its immutable order.
          // The UI cannot abandon it locally or create a replacement invoice.
          detailsOpen.value = true
          return false
        }
      }
      return await createOrder(create, label, context, version)
    } catch (e) {
      if (version === generation && order.value) {
        await check()
        if (version !== generation || !order.value) return false
        // Keep the failure visible after a successful database-only refresh.
        if (!settled(order.value?.status))
          error.value =
            e.message || 'Не удалось подготовить оплату. Попробуйте ещё раз.'
        detailsOpen.value = true
        return false
      }
      throw e
    } finally {
      if (mutationId === mutation) busy.value = false
    }
  }
  function resume() {
    if (order.value?.url) openPayment(order.value.url)
  }
  return {
    order,
    error,
    busy,
    checking,
    detailsOpen,
    bind,
    check,
    start,
    resume,
    clear,
  }
}
