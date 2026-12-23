import { orderTariffsByAdmin } from '../../billing/model/tariffOrder.js'

export const navigation = [
  { href: '#features', label: 'Возможности' },
  { href: '#pricing', label: 'Тарифы' },
  { href: '#how-it-works', label: 'Подключение' },
  { href: '#faq', label: 'Помощь' },
]

export function productBrandName(value) {
  const name = String(value || '').trim()
  if (
    !name ||
    /^калитка(?:\s+vpn)?$/i.test(name) ||
    /^remnawave(?:\s+fusion)?$/i.test(name)
  ) {
    return 'КАЛИТКА VPN'
  }
  return name
}

// Preserve configured order, and never invent an offer when data is unavailable.
export function publicOffers(value, status = 'ready') {
  if (status !== 'ready' || !Array.isArray(value)) return []
  return orderTariffsByAdmin(value).filter(
    (plan) =>
      plan &&
      plan.id &&
      plan.is_active === true &&
      Number(plan.included_devices) === 3 &&
      Number.isSafeInteger(plan.duration_days) &&
      Number(plan.duration_days) > 0 &&
      displayPrice(plan) !== '',
  )
}

export function publicHttpUrl(value) {
  if (typeof value !== 'string' || !value.trim()) return ''
  try {
    const url = new URL(value)
    return ['https:', 'http:'].includes(url.protocol) &&
      !url.username &&
      !url.password
      ? url.href
      : ''
  } catch {
    return ''
  }
}

// Display configured RUB only: no float multiplication or invented price.
export function displayPrice(value) {
  if (!value || (value.currency && value.currency !== 'RUB')) return ''
  let minor
  if (value.price_minor !== undefined) {
    if (
      typeof value.price_minor === 'number' &&
      !Number.isSafeInteger(value.price_minor)
    )
      return ''
    const text = String(value.price_minor)
    if (!/^\d{1,16}$/.test(text)) return ''
    minor = BigInt(text)
  } else {
    const text = String(value.price)
    if (!/^\d{1,14}(?:\.\d{1,2})?$/.test(text)) return ''
    const [whole, fraction = ''] = text.split('.')
    minor = BigInt(whole) * 100n + BigInt(fraction.padEnd(2, '0'))
  }
  if (minor <= 0n || minor > 9007199254740991n) return ''
  return `${(minor / 100n).toLocaleString('ru-RU')},${String(minor % 100n).padStart(2, '0')}`
}

export function purchaseAvailable(config) {
  return config?.purchase_available === true
}

export function landingCheckoutPath(offer, available) {
  if (!available || !offer?.id) return ''
  return `/register?section=billing&tariff=${encodeURIComponent(offer.id)}`
}

export function landingPricingState(config, status) {
  if (status === 'loading')
    return {
      title: 'Загружаем тарифы…',
      message: 'Подождите немного, пока загрузятся актуальные предложения.',
    }
  if (status === 'error')
    return {
      title: 'Не удалось загрузить тарифы',
      message:
        'Проверьте подключение и повторите загрузку. Актуальные условия также доступны в личном кабинете.',
    }
  if (!purchaseAvailable(config))
    return {
      title: 'Продажи временно закрыты',
      message: 'Оформление подписки сейчас недоступно. Попробуйте позже.',
    }
  return {
    title: 'Сейчас нет доступных тарифов',
    message:
      'Сейчас нет действующих предложений. Зайдите позже или откройте личный кабинет.',
  }
}

export function publicBypassOffers(config, status = 'ready') {
  if (
    status !== 'ready' ||
    config?.bypass_enabled !== true ||
    !Array.isArray(config.bypass_packages)
  )
    return []
  return config.bypass_packages.filter(
    (p) =>
      p &&
      p.id &&
      p.is_active === true &&
      Number.isSafeInteger(p.traffic_bytes) &&
      Number(p.traffic_bytes) > 0 &&
      displayPrice(p) !== '',
  )
}
export function publicLegalUrl(value) {
  if (typeof value === 'string') {
    const match =
      /^\/api\/public\/legal\/[a-f0-9]{64}\/(terms|rules|privacy)$/.exec(value)
    if (match) return `/documents/${match[1]}`
  }
  return publicHttpUrl(value)
}
export function landingMetadata(brand, config = {}) {
  const name = productBrandName(brand)
  const canonical = publicHttpUrl(config.landing_url)
  const url = canonical ? new URL('/', canonical).href : ''
  return {
    title: `${name} — VPN для ваших устройств`,
    description: `${name}: информация о доступных предложениях, инструкции по подключению и управление доступом в личном кабинете.`,
    url,
    image: url ? new URL('/logo.png', url).href : '',
  }
}
