import { MAX_DEVICES } from '../../billing/model/pricing.js'
export { MAX_DEVICES }

export const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
export const money = (n) =>
  Number(n).toLocaleString('ru-RU', { maximumFractionDigits: 2 })
export function groupCount(n) {
  const last = n % 10,
    lastTwo = n % 100
  return (
    n +
    ' ' +
    (lastTwo >= 11 && lastTwo <= 14
      ? 'групп'
      : last === 1
        ? 'группа'
        : last >= 2 && last <= 4
          ? 'группы'
          : 'групп')
  )
}
export function decimal(value) {
  const text = String(value ?? '')
    .trim()
    .replace(',', '.')
  return /^\d+(?:\.\d{1,2})?$/.test(text) ? Number(text) : NaN
}
export function normalizeSquads(data) {
  const raw = data?.response ?? data
  const list = Array.isArray(raw)
    ? raw
    : (raw?.internalSquads ??
      raw?.internal_squads ??
      raw?.squads ??
      raw?.data ??
      raw?.items ??
      [])
  const seen = new Set()
  return (Array.isArray(list) ? list : [])
    .map((s) => ({
      id: String(s.uuid || s.id || s.UUID || s.Id || ''),
      name: String(s.name || s.tag || s.Name || s.Tag || s.uuid || s.id || ''),
    }))
    .filter((s) => uuidPattern.test(s.id) && !seen.has(s.id) && seen.add(s.id))
}
export function tariffErrors(form) {
  const e = {},
    name = form.name.trim(),
    price = decimal(form.price),
    extra = decimal(form.extra_device_price)
  if (!name || [...name].length > 100)
    e.name = 'Название: от 1 до 100 символов.'
  if ([...form.description].length > 2000)
    e.description = 'Не более 2000 символов.'
  if (
    !Number.isFinite(price) ||
    price < 0 ||
    price > 1e9 ||
    (form.is_active && price === 0)
  )
    e.price =
      'Укажите цену до 1 млрд ₽ с точностью до копеек. Для продажи цена должна быть больше нуля.'
  if (
    !Number.isInteger(Number(form.duration_days)) ||
    Number(form.duration_days) < 1 ||
    Number(form.duration_days) > 3650
  )
    e.duration_days = 'Срок: от 1 до 3650 целых дней.'
  if (
    !Number.isInteger(Number(form.included_devices)) ||
    Number(form.included_devices) < 3 ||
    Number(form.included_devices) > MAX_DEVICES
  )
    e.included_devices = 'От 3 до 10 устройств — действующий предел Panel.'
  if (!Number.isFinite(extra) || extra < 0 || extra > 1e9)
    e.extra_device_price = 'Укажите неотрицательную цену с точностью до копеек.'
  if (
    !Number.isInteger(Number(form.sort_order)) ||
    Number(form.sort_order) < 0 ||
    Number(form.sort_order) > 1e6
  )
    e.sort_order = 'Порядок: целое число от 0 до 1 000 000.'
  if (
    form.squad_uuids.length > 100 ||
    form.squad_uuids.some((id) => !uuidPattern.test(id))
  )
    e.squad_uuids = 'Проверьте выбранные группы серверов.'
  else if (form.is_active && !form.squad_uuids.length)
    e.squad_uuids = 'Для продажи выберите хотя бы одну группу прямых серверов.'
  return e
}
export function payload(form) {
  return {
    id: form.id,
    name: form.name.trim(),
    description: form.description.trim(),
    price: decimal(form.price),
    duration_days: Number(form.duration_days),
    included_devices: Number(form.included_devices),
    extra_device_price: decimal(form.extra_device_price),
    sort_order: Number(form.sort_order),
    is_active: form.is_active,
    squad_uuids: [...form.squad_uuids],
    expected_revision: form.revision || '',
  }
}

export function tariffDraft(tariffs, tariff = null, copy = false) {
  const editing = tariff && !copy
  return {
    id: editing ? tariff.id : newId(),
    name: tariff ? (copy ? tariff.name + ' — копия' : tariff.name) : '',
    description: tariff?.description || '',
    price: tariff?.price ?? '',
    duration_days: tariff?.duration_days ?? 30,
    included_devices: tariff?.included_devices ?? 3,
    extra_device_price: tariff?.extra_device_price ?? '',
    is_active: editing ? tariff.is_active : false,
    sort_order: editing
      ? tariff.sort_order
      : Math.max(0, ...tariffs.map((item) => item.sort_order)) + 10,
    squad_uuids: [...(tariff?.squad_uuids || [])],
    revision: editing ? tariff.revision || '' : '',
  }
}

export function newId() {
  if (globalThis.crypto.randomUUID) return globalThis.crypto.randomUUID()
  const bytes = crypto.getRandomValues(new Uint8Array(16))
  bytes[6] = (bytes[6] & 15) | 64
  bytes[8] = (bytes[8] & 63) | 128
  const hex = [...bytes].map((b) => b.toString(16).padStart(2, '0')).join('')
  return [
    hex.slice(0, 8),
    hex.slice(8, 12),
    hex.slice(12, 16),
    hex.slice(16, 20),
    hex.slice(20),
  ].join('-')
}
