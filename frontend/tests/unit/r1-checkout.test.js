import test from 'node:test'
import assert from 'node:assert/strict'
import {
  createR1Checkout,
  canPay,
  resumeURL,
  orderMessage,
  orderStatusLabel,
  minorMoney,
  ownedOrder,
  isUnresolvedOrder,
  purchaseQuantityMaximum,
} from '../../src/features/billing/model/r1Checkout.js'
import { formatDateTime } from '../../src/shared/lib/format.js'
const owner = '00000000-0000-0000-0000-000000000001',
  id = '00000000-0000-0000-0000-000000000002'
const quote = (extra = {}) => ({
  schema_version: 1,
  id,
  owner_ref: owner,
  revision: 1,
  currency: 'RUB',
  kind: 'ordinary_period',
  amount_minor: 307,
  status: 'draft',
  access_state: 'pending',
  allowed_actions: ['view', 'pay'],
  purchased: { snapshot_hash: 'a'.repeat(64), devices: 5 },
  ...extra,
})
const options = () => ({
  schema_version: 1,
  owner_ref: owner,
  conditions: { revision: '1' },
  payments_available: true,
})
function fixture(overrides = {}) {
  const calls = [],
    state = {},
    api = {
      options: async () => options(),
      history: async () => [],
      read: async () => quote(),
      check: async (orderID) => {
        calls.push({ check: orderID })
        return api.read(orderID)
      },
      quote: async (s) => {
        calls.push(s)
        return quote()
      },
      preview: async (selection, grant) => {
        calls.push({ preview: selection, grant })
        return {
          schema_version: 1,
          owner_ref: owner,
          kind: selection.kind,
          product_ref: selection.product_ref,
          quantity: selection.quantity,
          amount_minor: 307,
          base_amount_minor: 204,
          extra_devices_amount_minor: 103,
          currency: 'RUB',
          revision: 1,
        }
      },
      open: async () => {
        calls.push('open')
        return quote({
          status: 'pending',
          allowed_actions: ['view', 'resume'],
          payment_url: 'https://pay.example.test/saved',
        })
      },
      ...overrides,
    }
  const c = createR1Checkout(api, state)
  c.bind(owner)
  return { c, state, calls }
}
test('same server selection, exact kopecks; Web/Mini use one controller', async () => {
  const first = fixture(),
    second = fixture()
  for (const f of [first, second]) {
    await f.c.load()
    await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 5 })
    assert.equal(f.state.order.amount_minor, 307)
  }
  assert.deepEqual(first.calls, second.calls)
  assert.equal(minorMoney(307), '3,07 ₽')
  assert.throws(() =>
    ownedOrder(quote({ amount_minor: 9007199254740992 }), owner),
  )
  assert.throws(() => ownedOrder(quote(), 'another-owner'))
})
test('preliminary estimate works while invoice creation stays unavailable', async () => {
  let opened = 0
  const f = fixture({
    options: async () => ({ ...options(), payments_available: false }),
    preview: async (selection) => ({
      schema_version: 1,
      owner_ref: owner,
      kind: selection.kind,
      product_ref: selection.product_ref,
      quantity: selection.quantity,
      amount_minor: 307,
      base_amount_minor: 204,
      extra_devices_amount_minor: 103,
      currency: 'RUB',
      revision: 1,
    }),
    open: async () => {
      opened++
      return quote()
    },
  })
  await f.c.load()
  assert.equal(
    await f.c.estimate({
      kind: 'ordinary_period',
      product_ref: id,
      quantity: 5,
    }),
    true,
  )
  assert.equal(f.state.preview.amount_minor, 307)
  assert.equal(f.state.preview.extra_devices_amount_minor, 103)
  assert.equal(f.state.order, null)
  assert.equal(await f.c.pay(), false)
  assert.equal(opened, 0)
})
test('unknown/creating/paid/scheduled never opens second invoice', async () => {
  for (const status of [
    'unknown',
    'creating',
    'paid',
    'access_pending',
    'purchased_scheduled',
  ]) {
    const extra =
      status === 'purchased_scheduled'
        ? {
            allocation: {
              start: '2028-03-01T00:00:00Z',
              end: '2028-03-31T00:00:00Z',
            },
          }
        : {}
    const f = fixture({ history: async () => [quote({ status, ...extra })] })
    await f.c.load()
    await f.c.pay()
    assert.equal(f.calls.length, 0)
    assert.equal(canPay(f.state.order), false)
    if (['paid', 'access_pending'].includes(status))
      assert.equal(await f.c.newPurchase(), false)
  }
})
test('locally expired order remains blocking while provider attempt is pending', async () => {
  const oldOrder = quote({ status: 'expired', attempt_state: 'pending' })
  const f = fixture({ history: async () => [oldOrder] })
  await f.c.load()
  assert.equal(isUnresolvedOrder(f.state.order), true)
  assert.equal(await f.c.newPurchase(), false)
  assert.equal(
    orderStatusLabel(f.state.order),
    'У провайдера ещё ожидается оплата',
  )
})
test('parallel confirmation single open; pending resume uses existing HTTPS URL', async () => {
  const f = fixture()
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 5 })
  await Promise.all([f.c.pay(), f.c.pay()])
  assert.equal(f.calls.filter((x) => x === 'open').length, 1)
  assert.equal(resumeURL(f.state.order), 'https://pay.example.test/saved')
  assert.equal(
    resumeURL(
      quote({
        status: 'unknown',
        payment_url: 'https://pay.example.test/saved',
        allowed_actions: ['resume'],
      }),
    ),
    null,
  )
  assert.equal(
    resumeURL(
      quote({
        status: 'pending',
        payment_url: 'javascript:alert(1)',
        allowed_actions: ['resume'],
      }),
    ),
    null,
  )
})
test('lost reply plus failed authoritative read disables repeat payment', async () => {
  let reads = 0,
    opens = 0
  const f = fixture({
    read: async () => {
      if (++reads > 1) throw new Error('offline')
      return quote()
    },
    open: async () => {
      opens++
      throw new Error('lost reply')
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 5 })
  await f.c.pay()
  await f.c.pay()
  assert.equal(opens, 1)
  assert.equal(f.state.uncertain, true)
  assert.equal(canPay(f.state.order, f.state.uncertain), false)
})
test('lost checkout reply with a saved pending invoice shows its real status', async () => {
  let reads = 0,
    opens = 0
  const pending = quote({
    status: 'pending',
    allowed_actions: ['view', 'resume', 'resolve'],
    payment_url: 'https://stage.example.test:8443/simulated/owned',
  })
  const f = fixture({
    read: async () => (++reads === 1 ? quote() : pending),
    open: async () => {
      opens++
      throw new Error('lost checkout response after provider creation')
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 5 })
  await f.c.pay()

  assert.equal(opens, 1)
  assert.equal(f.state.error, '')
  assert.equal(f.state.order.status, 'pending')
  assert.equal(resumeURL(f.state.order), pending.payment_url)
  assert.equal(orderStatusLabel(f.state.order), 'Ожидает оплату')
})
test('manual payment refresh performs provider check before showing the saved order state', async () => {
  let checks = 0
  const pending = quote({
    status: 'pending',
    allowed_actions: ['view', 'resume', 'resolve'],
    payment_url: 'https://pay.example.test/saved',
  })
  const f = fixture({
    check: async () => {
      checks++
      return pending
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 3 })
  assert.equal(await f.c.refresh(), true)
  assert.equal(checks, 1)
  assert.equal(f.state.order.status, 'pending')
})
test('failed provider check explains that the invoice remains unchanged', async () => {
  const f = fixture({
    check: async () => {
      throw Object.assign(new Error('payment check unavailable'), {
        code: 'payment_check_unavailable',
      })
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 3 })
  assert.equal(await f.c.refresh(), false)
  assert.match(f.state.error, /Счёт не изменён/)
  assert.match(f.state.error, /Повторите проверку позже/)
})
test('verified email prerequisite is actionable and safely requires a fresh draft', async () => {
  let opens = 0
  const f = fixture({
    open: async () => {
      opens++
      throw Object.assign(new Error('verified email required'), {
        code: 'verified_email_required',
      })
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 3 })
  await f.c.pay()
  assert.match(f.state.error, /подтверждённый email/)
  assert.match(f.state.error, /Счёт не создан, списания не было/)
  assert.equal(f.state.order.status, 'draft')
  assert.equal(opens, 1)

  await f.c.newPurchase()
  assert.equal(f.state.order, null)
  assert.equal(opens, 1, 'a fresh quote does not create a provider invoice')
})
test('active payment conflict explains that the existing provider invoice must resolve first', async () => {
  const f = fixture({
    open: async () => {
      throw Object.assign(new Error('active purchase requires resolution'), {
        code: 'active_purchase_requires_resolution',
      })
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 3 })
  await f.c.pay()
  assert.match(f.state.error, /провайдер ещё не закрыл/)
  assert.match(f.state.error, /Новый счёт пока создать нельзя/)
  assert.equal(f.state.order.status, 'draft')
})
test('provider minimum rejection explains why an add-on quote cannot be created', async () => {
  const f = fixture({
    quote: async () => {
      throw Object.assign(new Error('below provider minimum'), {
        code: 'below_psp_minimum',
      })
    },
  })
  await f.c.load()
  await f.c.select({ kind: 'device_extension', product_ref: id, quantity: 1 })
  assert.match(f.state.error, /ниже минимальной суммы счёта Platega/)
  assert.equal(f.state.order, null)
})
test('order history uses a clear label for unresolved financial states', () => {
  assert.equal(orderStatusLabel(quote({ status: 'pending' })), 'Ожидает оплату')
  assert.equal(
    orderStatusLabel(quote({ status: 'expired', attempt_state: 'pending' })),
    'У провайдера ещё ожидается оплата',
  )
  assert.equal(
    orderStatusLabel(quote({ status: 'unknown' })),
    'Результат уточняется — не оплачивайте повторно',
  )
})
test('authoritative refresh prevents stale draft payment and survives owner change', async () => {
  const f = fixture({
    read: async () =>
      quote({ status: 'unknown', allowed_actions: ['view', 'resolve'] }),
  })
  await f.c.load()
  await f.c.select({ kind: 'ordinary_period', product_ref: id, quantity: 5 })
  await f.c.pay()
  assert.equal(f.calls.filter((x) => x === 'open').length, 0)
  let release
  const delayed = fixture({
    options: () =>
      new Promise((resolve) => {
        release = resolve
      }),
  })
  const pending = delayed.c.load()
  delayed.c.bind('other')
  release(options())
  await pending
  assert.equal(delayed.state.order, null)
  assert.equal(delayed.state.options, null)
})
test('scheduled dates/future device count and addon remainder have explicit wording', () => {
  const scheduled = quote({
    status: 'purchased_scheduled',
    allocation: { start: '2028-03-01T00:00:00Z', end: '2028-03-31T00:00:00Z' },
  })
  const message = orderMessage(scheduled)
  assert.match(message, /запланирована/)
  assert.match(message, /1 мар\. 2028 г\./)
  assert.match(message, /5 устройств/)
  assert.match(message, /Текущие условия сохраняются/)
  const addon = quote({
    kind: 'device_extension',
    purchased: {
      snapshot_hash: 'a'.repeat(64),
      quoted_start: '2028-02-29T12:00:00Z',
      quoted_end: '2028-03-01T00:00:00Z',
    },
  })
  assert.match(orderMessage(addon), /новый срок подписки не добавляется/)
})

test('promo refreshes owner grants without changing a frozen order or opening PSP', async () => {
  let redeemed = 0,
    quoted = null
  const f = fixture({
    promo: async (code) => {
      assert.equal(code, 'DEMO20')
      redeemed++
      return { success: true, type: 'discount', value: 20 }
    },
    options: async () => ({
      ...options(),
      discounts: redeemed ? [{ ref: id, percent: 20 }] : [],
    }),
    quote: async (selection, grant) => {
      quoted = grant
      return quote()
    },
  })
  await f.c.load()
  assert.equal(await f.c.applyPromo('  DEMO20 '), true)
  assert.deepEqual(f.state.options.discounts, [{ ref: id, percent: 20 }])
  assert.equal(f.calls.length, 0)
  await f.c.select(
    { kind: 'ordinary_period', product_ref: id, quantity: 3 },
    id,
  )
  assert.equal(quoted, id)
  assert.equal(await f.c.applyPromo('DEMO20'), false)
  assert.equal(redeemed, 1)
  assert.equal(f.state.order.amount_minor, 307)
})
test('late promo response cannot expose a prior owner grant', async () => {
  let release
  const f = fixture({
    promo: () =>
      new Promise((resolve) => {
        release = resolve
      }),
  })
  await f.c.load()
  const pending = f.c.applyPromo('DEMO20')
  f.c.bind('00000000-0000-0000-0000-000000000003')
  release({ success: true, type: 'discount', value: 20 })
  assert.equal(await pending, false)
  assert.equal(f.state.options, null)
})

test('owner ten-device cap counts base and already purchased extra places', () => {
  const options = {
    maximum_devices: 20,
    conditions: { current: { devices: 3 } },
  }
  assert.equal(purchaseQuantityMaximum(options, 'ordinary_period'), 10)
  assert.equal(purchaseQuantityMaximum(options, 'device_extension'), 7)
  options.conditions.current.devices = 10
  assert.equal(purchaseQuantityMaximum(options, 'device_extension'), 0)
  options.maximum_devices = 5
  options.conditions.current.devices = 3
  assert.equal(purchaseQuantityMaximum(options, 'device_extension'), 2)
  assert.equal(purchaseQuantityMaximum({}, 'ordinary_period'), 10)
})

test('per-tariff included-device count may be below the former global default', () => {
  const options = {
    maximum_devices: 2,
    conditions: { current: { devices: 1 } },
  }
  assert.equal(purchaseQuantityMaximum(options, 'ordinary_period'), 2)
  assert.equal(purchaseQuantityMaximum(options, 'device_extension'), 1)
  assert.equal(
    purchaseQuantityMaximum({ maximum_devices: 0 }, 'ordinary_period'),
    10,
  )
})

test('purchase dates use localized time and invalid dates fail closed', () => {
  assert.match(orderMessage(quote({ status: 'fulfilled' })), /Покупка учтена/)
  const scheduled = quote({
    status: 'purchased_scheduled',
    purchased: {
      snapshot_hash: 'b'.repeat(64),
      devices: 1,
      quoted_start: '2027-01-06T05:01:43.472Z',
      quoted_end: '2027-02-06T05:01:43.472Z',
    },
    allocation: {
      start: '2027-01-06T05:01:43.472Z',
      end: '2027-02-06T05:01:43.472Z',
    },
  })
  assert.doesNotThrow(() => ownedOrder(scheduled, owner))
  assert.doesNotThrow(() => orderMessage(scheduled))
  assert.equal(formatDateTime('not a date'), '—')
})

test('subscription review never creates a draft and explicit confirmation skips old history', async () => {
  const request = { kind: 'ordinary_period', product_ref: id, quantity: 5 }
  const old = quote({
    status: 'pending',
    allowed_actions: ['view', 'resume'],
    payment_url: 'https://pay.example.test/old',
  })
  let historyReads = 0
  const intents = []
  const f = fixture({
    history: async () => {
      historyReads++
      return [old]
    },
    quote: async (selection, grant, intent) => {
      intents.push({ selection, grant, intent })
      return quote({
        payment_method: intent.method,
        purchased: { ...old.purchased, offer_id: id },
      })
    },
  })
  await f.c.load({ includeHistory: false })
  await f.c.estimate(request)
  assert.equal(historyReads, 0)
  assert.equal(intents.length, 0)
  assert.equal(f.state.order, null)
  const intent = { key: 'first', method: 11, amount: 307, grant: 'promo', selection: request }
  const [first, repeatedClick] = await Promise.all([
    f.c.confirmSubscription(intent), f.c.confirmSubscription(intent),
  ])
  assert.equal(first, true)
  assert.equal(repeatedClick, false)
  assert.equal(intents.length, 1)
  assert.equal(intents[0].grant, 'promo')
  assert.equal(intents[0].intent.method, 11)
  assert.equal(resumeURL(f.state.order), 'https://pay.example.test/saved')
  assert.equal(await f.c.confirmSubscription({ ...intent, key: 'second' }), true)
  assert.deepEqual(intents.map(({ intent }) => intent.key), ['first', 'second'])
})

test('lost create response reads the original invoice and rejects a different quoted total', async () => {
  const selection = { kind: 'ordinary_period', product_ref: id, quantity: 5 }
  const draft = quote({ payment_method: 2, purchased: { ...quote().purchased, offer_id: id } })
  let opens = 0
  const f = fixture({
    quote: async () => draft,
    open: async () => {
      opens++
      throw new Error('network timeout')
    },
    read: async () => ({ ...draft, status: 'pending', allowed_actions: ['resume'], payment_url: 'https://pay.example.test/existing' }),
  })
  const intent = { key: 'retry', method: 2, amount: 307, grant: '', selection }
  assert.equal(await f.c.confirmSubscription(intent), true)
  assert.equal(resumeURL(f.state.order), 'https://pay.example.test/existing')
  assert.equal(await f.c.confirmSubscription({ ...intent, amount: 999 }), false)
  assert.equal(opens, 1)
  assert.equal(resumeURL({ ...f.state.order, superseded: true }), null)
  assert.equal(resumeURL({ ...f.state.order, invoice_expires_at: '2000-01-01T00:00:00Z' }), null)
})
