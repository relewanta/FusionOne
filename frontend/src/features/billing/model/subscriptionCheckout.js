import { periodLabel, plural } from '../../../shared/lib/format.js'
import { resumeOrder } from './orderReturn.js'

export function subscriptionMonths(days) {
  return days >= 365 && days % 365 === 0 ? (days / 365) * 12 : days / 30
}

export function subscriptionPeriod(days) {
  const months = subscriptionMonths(days)
  return Number.isInteger(months) && months > 0
    ? `${months} ${plural(months, 'месяц', 'месяца', 'месяцев')}`
    : periodLabel(days)
}

export function subscriptionOffers(offers) {
  const periods = new Set()
  return offers.filter((offer) => {
    const months = subscriptionMonths(offer.duration_days)
    if (periods.has(months)) return false
    periods.add(months)
    return true
  })
}

export function subscriptionPaymentStep(order) {
  if (
    order?.status === 'fulfilled' &&
    (order.activation_confirmed || order.access_state === 'ready')
  )
    return 3
  return order?.payment_confirmed ? 2 : 1
}

export function subscriptionPaymentIssue(order) {
  if (order?.status === 'refunded') return 'Платёж возвращён.'
  if (order?.requires_review || order?.status === 'resolution_required')
    return 'Заказ проверяет служба поддержки. Повторная оплата этого счёта не требуется.'
  if (order?.status === 'expired') return 'Срок действия счёта истёк.'
  if (order?.status === 'cancelled') return 'Платёжная система отменила счёт.'
  if (order?.status === 'failed') return 'Оплата не прошла.'
  if (order?.superseded && !order.payment_confirmed)
    return 'Для текущей покупки создан другой счёт.'
  return ''
}

export function rememberSubscriptionIntent(storage, owner, intent, newKey) {
  const name = `fusion:subscription-checkout:${owner}`
  const parameters = JSON.stringify(intent)
  let previous
  try {
    previous = JSON.parse(storage?.getItem(name) || 'null')
  } catch {
    // A restricted browser can still retain the intent in the mounted flow.
  }
  const key =
    previous?.parameters === parameters && typeof previous.key === 'string'
      ? previous.key
      : newKey()
  try {
    storage?.setItem(name, JSON.stringify({ parameters, key }))
  } catch {
    // Session persistence is best effort. The caller retains the key in memory.
  }
  return { ...intent, key }
}

export function forgetSubscriptionIntent(owner) {
  try {
    window.sessionStorage.removeItem(`fusion:subscription-checkout:${owner}`)
  } catch {
    // Storage can be disabled by the browser.
  }
}

export function subscriptionTracking(owner, orderID) {
  try {
    const key = `fusion:subscription-tracking:${owner}`
    if (orderID === undefined)
      return resumeOrder(window.sessionStorage.getItem(key))
    if (resumeOrder(orderID)) window.sessionStorage.setItem(key, orderID)
    else window.sessionStorage.removeItem(key)
  } catch {
    // The order still exists on the server when this browser disables storage.
  }
  return ''
}
