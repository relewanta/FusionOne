/** @typedef {{price:number,included_devices:number,extra_device_price:number}} Plan */
export const MAX_DEVICES = 10

/** Deterministic preview. The backend always confirms the final quote. */
export function subscriptionQuote(plan, requestedDevices, discount = 0) {
  const included = Number(plan.included_devices || 0)
  const devices = Math.max(Number(requestedDevices || 0), included)
  let cents =
    Math.round(Number(plan.price || 0) * 100) +
    (devices - included) *
      Math.round(Number(plan.extra_device_price || 0) * 100)
  if (discount > 0) cents = Math.round((cents * (100 - Number(discount))) / 100)
  return { amount: cents / 100, devices }
}
export function renewalDevices(user) {
  return (
    Number(user?.scheduled_device_limit || 0) ||
    Number(user?.devices_count || 0)
  )
}

/** Promo percentages apply only to the explicitly allowed plans. */
export function promoDiscountForTariff(user, plan) {
  const percent = Number(user?.active_discount || 0)
  if (!plan || !Number.isInteger(percent) || percent <= 0 || percent > 100)
    return 0
  const ids = user?.discount_tariff_ids
  // The current profile contract always supplies a tariff scope.
  if (!Array.isArray(ids)) return 0
  return !ids.length || ids.includes(plan.id) ? percent : 0
}

export function promoDiscountSummary(user, plans = []) {
  const percent = Number(user?.active_discount || 0)
  if (percent <= 0) return ''
  const ids = user?.discount_tariff_ids
  const scope =
    Array.isArray(ids) && ids.length
      ? ids
          .map(
            (id) =>
              plans.find((plan) => plan.id === id)?.name || 'выбранный тариф',
          )
          .join(', ')
      : 'все тарифы'
  return `Скидка ${percent}%: ${scope}. На одну оплату.${user?.discount_reserved ? ' Уже применена к выставленному счёту.' : ''}`
}
