import { describe, expect, it } from 'vitest'
import {
  displayPrice,
  publicHttpUrl,
  publicOffers,
} from '../../src/features/landing/model/content.js'
import { subscriptionQuote } from '../../src/features/billing/model/pricing.js'

describe('public landing offer model', () => {
  it('keeps only active, supported subscription offers in ready state', () => {
    const offers = publicOffers([
      {
        id: 'monthly',
        is_active: true,
        included_devices: 3,
        duration_days: 30,
        price_minor: 59900,
      },
      {
        id: 'inactive',
        is_active: false,
        included_devices: 3,
        duration_days: 30,
        price_minor: 59900,
      },
      {
        id: 'unsupported-currency',
        is_active: true,
        included_devices: 3,
        duration_days: 30,
        currency: 'USD',
        price_minor: 59900,
      },
    ])

    expect(offers.map(({ id }) => id)).toEqual(['monthly'])
    expect(publicOffers([{ id: 'monthly' }], 'loading')).toEqual([])
  })

  it('formats configured RUB prices without floating point drift', () => {
    expect(displayPrice({ currency: 'RUB', price_minor: 1099 })).toBe('10,99')
    expect(displayPrice({ currency: 'USD', price_minor: 1099 })).toBe('')
  })

  it('rejects credentials in public links', () => {
    expect(publicHttpUrl('https://example.test/offer')).toBe(
      'https://example.test/offer',
    )
    expect(publicHttpUrl('https://user:pass@example.test/offer')).toBe('')
  })
})

describe('subscription quote preview', () => {
  it('preserves included devices and prices only extra device slots', () => {
    expect(
      subscriptionQuote(
        { price: 199, included_devices: 3, extra_device_price: 50 },
        5,
      ),
    ).toEqual({ amount: 299, devices: 5 })
  })
})
