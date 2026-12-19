// Candidate R1 display preview of a SERVER snapshot. Not a client price DTO or
// authority for checkout; only the server freezes terms/rounding/PSP minimum.
// Decimal strings avoid JSON Number precision loss, including intermediate ns.
const MAX = 9223372036854775807n
const fail = (code) => {
  throw Object.assign(new Error(code), { code })
}
function integer(value) {
  if (typeof value !== 'string' || !/^(0|[1-9]\d{0,18})$/.test(value))
    fail('invalid_input')
  const n = BigInt(value)
  if (n > MAX) fail('invalid_input')
  return n
}
export function exactAddonPreview(snapshot) {
  const policy = snapshot.rounding_policy
  if (!policy) fail('policy_required')
  if (!['half_up', 'floor', 'ceil'].includes(policy)) fail('invalid_policy')
  const rate = integer(snapshot.rate_minor),
    quantity = integer(snapshot.quantity)
  const remaining = integer(snapshot.remaining_ns),
    basis = integer(snapshot.basis_seconds)
  const minimum = integer(snapshot.psp_minimum_minor)
  if (basis === 0n) fail('invalid_input')
  const denominator = basis * 1000000000n
  const numerator = rate * quantity * remaining
  let amount = numerator / denominator
  const remainder = numerator % denominator
  if (
    (policy === 'ceil' && remainder > 0n) ||
    (policy === 'half_up' && 2n * remainder >= denominator)
  )
    amount++
  if (amount > MAX) fail('amount_overflow')
  const decision =
    amount === 0n
      ? 'zero_amount_requires_resolution'
      : amount < minimum
        ? 'below_psp_minimum'
        : 'ready'
  return Object.freeze({ amount_minor: amount.toString(), decision })
}
