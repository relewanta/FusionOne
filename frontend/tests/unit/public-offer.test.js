import test from 'node:test'
import assert from 'node:assert/strict'
import {
  publicOffers,
  publicBypassOffers,
  displayPrice,
  publicLegalUrl,
  landingMetadata,
  landingCheckoutPath,
  landingPricingState,
  purchaseAvailable,
  productBrandName,
} from '../../src/features/landing/model/content.js'

test('brand aliases resolve to the canonical product name', () => {
  for (const value of [
    '',
    undefined,
    'Калитка VPN',
    'КАЛИТКА VPN',
    'Remnawave Fusion',
  ])
    assert.equal(productBrandName(value), 'КАЛИТКА VPN')
  assert.equal(productBrandName('My VPN'), 'My VPN')
  assert.match(landingMetadata('', {}).title, /^КАЛИТКА VPN/)
})

test('only explicit complete R1 offers and configured available bypass are advertised', () => {
  const plan = {
    id: 'plan',
    is_active: true,
    price: '199.01',
    included_devices: 3,
    duration_days: 30,
  }
  assert.deepEqual(
    publicOffers([
      plan,
      { ...plan, included_devices: 10 },
      { ...plan, price: 0 },
      { ...plan, is_active: undefined },
    ]),
    [plan],
  )
  for (const state of ['loading', 'error'])
    assert.deepEqual(publicOffers([plan], state), [])
  const pack = {
    id: 'pack',
    name: 'Configured package',
    is_active: true,
    traffic_bytes: 1000000000,
    price_minor: '101',
  }
  for (const state of ['loading', 'error'])
    assert.deepEqual(
      publicBypassOffers(
        { bypass_enabled: true, bypass_packages: [pack] },
        state,
      ),
      [],
    )
  for (const bypass_enabled of [false, undefined, null])
    assert.deepEqual(
      publicBypassOffers({ bypass_enabled, bypass_packages: [pack] }),
      [],
    )
  assert.deepEqual(
    publicBypassOffers({
      bypass_enabled: true,
      bypass_packages: [
        pack,
        { ...pack, is_active: false },
        { ...pack, price_minor: '0' },
      ],
    }),
    [pack],
  )
})

test('landing separates closed sales from an empty active tariff list', () => {
  const plan = { id: 'plan / current', is_active: true }
  assert.equal(purchaseAvailable({ purchase_available: true }), true)
  for (const value of [undefined, false, 1, 'true'])
    assert.equal(purchaseAvailable({ purchase_available: value }), false)

  assert.equal(
    landingPricingState({ purchase_available: false }, 'ready').title,
    'Продажи временно закрыты',
  )
  assert.equal(
    landingPricingState({ purchase_available: true }, 'ready').title,
    'Сейчас нет доступных тарифов',
  )
  assert.equal(
    landingPricingState({ purchase_available: false }, 'ready').message,
    'Оформление подписки сейчас недоступно. Попробуйте позже.',
  )
  assert.equal(
    landingPricingState({ purchase_available: true }, 'ready').message,
    'Сейчас нет действующих предложений. Зайдите позже или откройте личный кабинет.',
  )
  assert.equal(landingCheckoutPath(plan, false), '')
  assert.equal(
    landingCheckoutPath(plan, true),
    '/register?section=billing&tariff=plan%20%2F%20current',
  )
  assert.equal(landingCheckoutPath(null, true), '')
})

test('configured prices are displayed in exact kopecks without float rounding', () => {
  assert.equal(displayPrice({ price_minor: '101' }), '1,01')
  assert.equal(displayPrice({ price: '101.01' }), '101,01')
  assert.equal(displayPrice({ price: 199.1 }), '199,10')
  for (const p of [
    { price: '1.001' },
    { price: null },
    { price_minor: '-1' },
    { price: 0 },
    { price_minor: '101', currency: 'USD' },
  ])
    assert.equal(displayPrice(p), '')
})
test('canonical legal documents use their stable public page while safe public URLs remain accepted', () => {
  const path = `/api/public/legal/${'a'.repeat(64)}/terms`
  assert.equal(publicLegalUrl(path), '/documents/terms')
  for (const path of [
    '/privacy',
    '//evil.test',
    '/api/public/legal/nope/terms',
    'https://user:secret@example.test',
  ])
    assert.equal(publicLegalUrl(path), '')
})
test('social metadata uses configured root only and clears unknown canonical origin', () => {
  const m = landingMetadata('Калитка VPN', {
    landing_url: 'https://example.test/?tracking=1#x',
  })
  assert.equal(m.url, 'https://example.test/')
  assert.equal(m.image, 'https://example.test/logo.png')
  assert.match(m.description, /информация о доступных предложениях/)
  assert.equal(landingMetadata('VPN', {}).url, '')
  assert.equal(
    landingMetadata('VPN', { landing_url: 'https://user:secret@example.test' })
      .image,
    '',
  )
})
