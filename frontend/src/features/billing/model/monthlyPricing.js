// Informational server rates, never a substitute for an immutable order quote.
export function monthlyPricing(payload) {
  const p = payload?.pricing
  if (
    !p ||
    p.currency !== 'RUB' ||
    ![
      'period_days',
      'period_seconds',
      'included_devices',
      'base_minor',
      'extra_place_minor',
    ].every((key) => Number.isSafeInteger(p[key]) && p[key] > 0) ||
    p.period_seconds !== p.period_days * 86400 ||
    !Number.isSafeInteger(payload.devices) ||
    payload.devices < p.included_devices ||
    payload.devices > 10 ||
    !Number.isSafeInteger(payload.amount_minor)
  )
    return null
  const amount =
    BigInt(p.base_minor) +
    BigInt(payload.devices - p.included_devices) * BigInt(p.extra_place_minor)
  if (
    amount > BigInt(Number.MAX_SAFE_INTEGER) ||
    amount !== BigInt(payload.amount_minor)
  )
    return null
  return { ...p }
}
