// Canonical v1 decoder. Validation never authorizes an action.
const kinds = ['ordinary_period', 'device_extension', 'bypass_pack']
const states = [
  'draft',
  'creating',
  'unknown',
  'pending',
  'paid',
  'access_pending',
  'purchased_scheduled',
  'fulfilled',
  'failed',
  'cancelled',
  'expired',
  'resolution_required',
  'refunded',
]
const access = [
  'pending',
  'unknown',
  'ready',
  'disabled',
  'banned',
  'recovery_hold',
  'expired',
]
const actions = [
  'pay',
  'resume',
  'refresh',
  'resolve',
  'cancel',
  'view',
  'refund_request',
]
const fail = (code) => {
  throw Object.assign(new Error(code), { code })
}
const uuid = (v) =>
  typeof v === 'string' &&
  /^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/.test(v)
const integer = (v) => Number.isSafeInteger(v)
// Check numeric lexemes before they can lose precision in JSON.parse. The DTOs
// are flat; allowed_actions is the only array, and all fields are allowlisted.
function parse(raw, fields) {
  let value
  try {
    value = JSON.parse(raw)
  } catch {
    fail('invalid_payload')
  }
  if (!value || Array.isArray(value) || typeof value !== 'object')
    fail('invalid_payload')
  const tokens =
    raw.match(
      /"(?:\\.|[^"\\])*"|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null|[{}\[\],:]/g,
    ) || []
  const seen = new Set()
  for (let i = 0; i < tokens.length - 1; i++) {
    if (tokens[i + 1] !== ':') continue
    const key = JSON.parse(tokens[i])
    if (seen.has(key) || !fields.includes(key)) fail('invalid_payload')
    seen.add(key)
    if (
      ['amount_minor', 'schema_version', 'revision', 'quantity'].includes(key)
    ) {
      const number = tokens[i + 2]
      if (!/^-?(0|[1-9]\d*)$/.test(number)) fail('invalid_payload')
      const digits = number.replace('-', '')
      const bound = number.startsWith('-')
        ? '9223372036854775808'
        : '9223372036854775807'
      if (
        digits.length > bound.length ||
        (digits.length === bound.length && digits > bound)
      )
        fail('invalid_payload')
    }
  }
  for (const key of Object.keys(value))
    if (!fields.includes(key)) fail('invalid_payload')
  return value
}
function base(v, context) {
  if (v.schema_version !== 1) fail('unsupported_version')
  if (!context.owner || v.owner_ref !== context.owner) fail('owner_mismatch')
  if (v.currency !== 'RUB') fail('currency_unsupported')
  if (!integer(v.revision) || v.revision <= 0) fail('revision_invalid')
}
export function decodeOrderRequest(raw, context) {
  const v = parse(raw, [
    'schema_version',
    'owner_ref',
    'kind',
    'product_ref',
    'quantity',
    'currency',
    'revision',
  ])
  base(v, context)
  if (
    !kinds.includes(v.kind) ||
    !uuid(v.product_ref) ||
    !integer(v.quantity) ||
    v.quantity <= 0
  )
    fail('selection_invalid')
  return Object.freeze(v)
}
export function decodeOrderQuote(raw, context) {
  const v = parse(raw, [
    'schema_version',
    'id',
    'owner_ref',
    'kind',
    'amount_minor',
    'currency',
    'revision',
    'valid_until',
    'status',
    'access_state',
    'allowed_actions',
  ])
  base(v, context)
  if (
    !context.maximum_known ||
    !integer(context.maximum_minor) ||
    context.maximum_minor < 0
  )
    fail('capability_required')
  if (
    !integer(v.amount_minor) ||
    v.amount_minor <= 0 ||
    v.amount_minor > context.maximum_minor
  )
    fail('amount_out_of_range')
  if (
    !uuid(v.id) ||
    !kinds.includes(v.kind) ||
    typeof v.valid_until !== 'string' ||
    !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/.test(v.valid_until) ||
    !Number.isFinite(Date.parse(v.valid_until)) ||
    new Date(v.valid_until).toISOString().replace('.000Z', 'Z') !==
      v.valid_until
  )
    fail('quote_invalid')
  if (
    !states.includes(v.status) ||
    !access.includes(v.access_state) ||
    !Array.isArray(v.allowed_actions) ||
    v.allowed_actions.some((a) => !actions.includes(a)) ||
    new Set(v.allowed_actions).size !== v.allowed_actions.length
  )
    fail('quote_invalid')
  return Object.freeze({
    ...v,
    allowed_actions: Object.freeze([...v.allowed_actions]),
  })
}
export function decodeOrderError(raw) {
  const v = parse(raw, ['error_code', 'revision', 'code', 'error'])
  if (
    typeof v.error_code !== 'string' ||
    !v.error_code ||
    !integer(v.revision) ||
    v.revision < 0 ||
    (v.code != null &&
      (typeof v.code !== 'string' || (v.code && v.code !== v.error_code))) ||
    (v.error != null && typeof v.error !== 'string')
  )
    fail('invalid_error')
  return Object.freeze(v)
}
