import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { expect, it } from 'vitest'
import SubscriptionPaymentStatus from '../../src/features/billing/components/SubscriptionPaymentStatus.vue'
import {
  rememberSubscriptionIntent,
  subscriptionOffers,
  subscriptionPeriod,
} from '../../src/features/billing/model/subscriptionCheckout.js'

const pending = {
  status: 'pending',
  amount_minor: 30001,
  allowed_actions: ['view', 'resume'],
  payment_url: 'https://pay.example.test/saved',
  purchased: { duration_days: 90 },
}
const renderPayment = (order, channel) =>
  renderToString(createSSRApp(SubscriptionPaymentStatus, { order, channel }))

it.each(['web', 'miniapp'])(
  'renders the same verified three-stage checkout in %s',
  async (channel) => {
    const awaiting = await renderPayment(pending, channel)
    expect(awaiting).toContain('3 месяца')
    expect(awaiting).toContain('Оплатить 300,01 ₽')
    expect(awaiting).not.toContain('Ключ обновлён')
    const provisioning = await renderPayment(
      { ...pending, status: 'access_pending', payment_confirmed: true },
      channel,
    )
    expect(provisioning).toMatch(
      /aria-current="step"[^>]*>.*?Платёж подтверждён/,
    )
    expect(provisioning).not.toContain('Оплатить 300,01 ₽')
    const review = await renderPayment(
      {
        ...pending,
        status: 'resolution_required',
        payment_confirmed: true,
        requires_review: true,
      },
      channel,
    )
    expect(review).toContain('Заказ проверяет служба поддержки.')
    const done = await renderPayment(
      {
        ...pending,
        status: 'fulfilled',
        payment_confirmed: true,
        activation_confirmed: true,
      },
      channel,
    )
    expect(done).toMatch(/aria-current="step"[^>]*>.*?Подписка активирована/)
  },
)

it('retains the request key across reloads, scoped to the owner and selected inputs', () => {
  const values = new Map()
  const storage = {
    getItem: (key) => values.get(key),
    setItem: (key, value) => values.set(key, value),
  }
  let counter = 0
  const next = () => String(++counter)
  const initial = {
    method: 2,
    amount: 30001,
    selection: { product_ref: 'annual' },
  }
  expect(rememberSubscriptionIntent(storage, 'owner', initial, next).key).toBe(
    '1',
  )
  expect(rememberSubscriptionIntent(storage, 'owner', initial, next).key).toBe(
    '1',
  )
  expect(rememberSubscriptionIntent(storage, 'other', initial, next).key).toBe(
    '2',
  )
  expect(
    rememberSubscriptionIntent(
      storage,
      'owner',
      { ...initial, method: 11 },
      next,
    ).key,
  ).toBe('3')
  values.delete('fusion:subscription-checkout:owner')
  expect(rememberSubscriptionIntent(storage, 'owner', initial, next).key).toBe(
    '4',
  )
})

it('uses configured periods and keeps the first catalog offer for equivalent month counts', () => {
  expect(subscriptionPeriod(365)).toBe('12 месяцев')
  expect(
    subscriptionOffers([
      { id: 'configured-year', duration_days: 365 },
      { id: 'other-year', duration_days: 360 },
      { id: 'one-month', duration_days: 30 },
    ]).map(({ id }) => id),
  ).toEqual(['configured-year', 'one-month'])
})
