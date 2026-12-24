import { apiFixture, fixtureProfile, publicConfig } from './fixtures.js'

const activeDeviceLimit = 5

const scenarioNames = new Set([
  'active',
  'expired',
  'none',
  'consent',
  'onboarding',
  'empty',
  'error',
  'loading',
])

const cookie = (header, name) => {
  const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  return header.match(new RegExp(`(?:^|;\\s*)${escaped}=([^;]*)`))?.[1] || ''
}

const clone = (value) => structuredClone(value)

function sendJson(response, value, status = 200) {
  response.statusCode = status
  response.setHeader('content-type', 'application/json; charset=utf-8')
  response.setHeader('cache-control', 'no-store')
  response.end(JSON.stringify(value))
}

function readJson(request) {
  if (
    !String(request.headers['content-type'] || '').includes('application/json')
  ) {
    request.resume()
    return Promise.resolve({})
  }
  return new Promise((resolve) => {
    const chunks = []
    let size = 0
    request.on('data', (chunk) => {
      size += chunk.length
      if (size <= 1024 * 1024) chunks.push(chunk)
    })
    request.on('end', () => {
      try {
        resolve(JSON.parse(Buffer.concat(chunks).toString('utf8') || '{}'))
      } catch {
        resolve({})
      }
    })
    request.on('error', () => resolve({}))
  })
}

function emptyFixture(value) {
  if (Array.isArray(value)) return []
  if (!value || typeof value !== 'object') return value
  const result = clone(value)
  for (const [key, child] of Object.entries(result)) {
    if (Array.isArray(child)) result[key] = []
    else if (child && typeof child === 'object')
      result[key] = emptyFixture(child)
  }
  if (Array.isArray(result.data)) result.total = 0
  return result
}

function mockToolbar() {
  return `<script>
(() => {
  const scenarios = [
    ['active', 'Активная подписка'], ['expired', 'Истёкшая подписка'],
    ['none', 'Без подписки'], ['consent', 'Документы и согласие'],
    ['onboarding', 'Онбординг'], ['empty', 'Пустые списки'],
    ['error', 'Ошибки API'], ['loading', 'Медленная загрузка'],
  ];
  const readCookie = (key) => document.cookie.match(new RegExp('(?:^|;\\s*)' + key + '=([^;]*)'))?.[1];
  const box = document.createElement('aside');
  box.setAttribute('aria-label', 'DEV Mock API controls');
  box.id = 'fusion-dev-mocks';
  box.innerHTML = \`<style>
#fusion-dev-mocks{position:fixed;inset:0;z-index:99999;overflow:hidden;pointer-events:none;font:12px/1.4 system-ui,sans-serif;color:#f8fafc}
#fusion-dev-mocks *{box-sizing:border-box}
#fusion-dev-mocks .backdrop{position:absolute;inset:0;width:100%;height:100%;margin:0;padding:0;border:0;border-radius:0;background:#02061788;opacity:0;pointer-events:none;transition:opacity 220ms ease}
#fusion-dev-mocks .panel{position:absolute;top:max(12px,env(safe-area-inset-top,0px));right:env(safe-area-inset-right,0px);bottom:max(12px,env(safe-area-inset-bottom,0px));width:min(360px,calc(100vw - 52px));max-height:calc(100dvh - max(24px,env(safe-area-inset-top,0px) + env(safe-area-inset-bottom,0px)));overflow-y:auto;overscroll-behavior:contain;padding:58px 16px 16px;border:1px solid #475569;border-right:0;border-radius:14px 0 0 14px;background:#111827;box-shadow:0 12px 40px #0008;transform:translateX(calc(100% + env(safe-area-inset-right,0px)));transition:transform 260ms cubic-bezier(.2,.8,.2,1);pointer-events:none}
#fusion-dev-mocks .tab{position:absolute;top:max(12px,env(safe-area-inset-top,0px));right:env(safe-area-inset-right,0px);z-index:2;width:34px;min-height:68px;margin:0;padding:9px 7px;border:1px solid #64748b;border-right:0;border-radius:9px 0 0 9px;background:#1d4ed8;color:#fff;font:700 12px/1 system-ui,sans-serif;letter-spacing:.08em;writing-mode:vertical-rl;cursor:pointer;pointer-events:auto;box-shadow:0 5px 16px #0005}
#fusion-dev-mocks .tab:hover{background:#2563eb}
#fusion-dev-mocks .tab:focus-visible,#fusion-dev-mocks button:focus-visible,#fusion-dev-mocks select:focus-visible{outline:2px solid #93c5fd;outline-offset:2px}
#fusion-dev-mocks .panel strong{display:block;margin-bottom:8px;font-size:14px}
#fusion-dev-mocks label{display:block;margin-bottom:8px;color:#cbd5e1}
#fusion-dev-mocks .credentials{margin:0 0 10px;padding:9px;border:1px solid #334155;border-radius:8px;background:#0f172a;color:#cbd5e1}
#fusion-dev-mocks .credentials p{margin:0 0 4px}
#fusion-dev-mocks .credentials p:last-child{margin-bottom:0}
#fusion-dev-mocks code{color:#f8fafc;font:600 12px/1.4 ui-monospace,monospace}
#fusion-dev-mocks select,#fusion-dev-mocks .panel button{width:100%;margin-top:4px;padding:9px;border:1px solid #475569;border-radius:7px;background:#1f2937;color:inherit;font:inherit}
#fusion-dev-mocks .actions{display:grid;grid-template-columns:1fr 1fr;gap:6px}
#fusion-dev-mocks .panel button{cursor:pointer}
#fusion-dev-mocks .panel button:hover{background:#334155}
#fusion-dev-mocks.is-open{pointer-events:auto}
#fusion-dev-mocks.is-open .backdrop{opacity:1;pointer-events:auto}
#fusion-dev-mocks.is-open .panel{transform:translateX(0);pointer-events:auto}
@media(prefers-reduced-motion:reduce){#fusion-dev-mocks .backdrop,#fusion-dev-mocks .panel{transition:none}}
</style><button class="backdrop" type="button" aria-label="Закрыть панель DEV"></button><section class="panel" id="fusion-dev-mocks-panel" aria-label="DEV · Mock API" aria-hidden="true" inert><strong>DEV · Mock API</strong><div class="credentials" aria-label="Данные для тестового входа"><p>Email: <code>demo@fusionone.test</code></p><p>OTP-код: <code>123456</code></p></div><button class="quick-login" data-quick-login data-demo-email="demo@fusionone.test" type="button">Быстрый вход в демо-аккаунт</button><label>Сценарий<select aria-label="Сценарий Mock API"></select></label><div class="actions"><button data-open="/login">Email · 123456</button><button data-open="/app/">Telegram</button><button data-open="/dashboard">Кабинет</button><button data-open="/admin">Админка</button><button data-open="/onboarding">Документы</button><button data-open="/admin?devLogin=1">Вход админа</button></div><button data-reset>Сбросить демо и выйти</button></section><button class="tab" type="button" aria-controls="fusion-dev-mocks-panel" aria-expanded="false" aria-label="Открыть панель DEV">DEV</button>\`;
  document.body.append(box);
  const panel = box.querySelector('.panel');
  const tab = box.querySelector('.tab');
  const setOpen = (open) => {
    box.classList.toggle('is-open', open);
    tab.setAttribute('aria-expanded', String(open));
    tab.setAttribute('aria-label', open ? 'Закрыть панель DEV' : 'Открыть панель DEV');
    panel.setAttribute('aria-hidden', String(!open));
    panel.toggleAttribute('inert', !open);
    if (open) panel.querySelector('select').focus();
    else tab.focus();
  };
  tab.addEventListener('click', () => setOpen(!box.classList.contains('is-open')));
  box.querySelector('.backdrop').addEventListener('click', () => setOpen(false));
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && box.classList.contains('is-open')) setOpen(false);
  });
  const select = box.querySelector('select');
  const current = decodeURIComponent(readCookie('fusion_dev_scenario') || 'active');
  for (const [value, label] of scenarios) {
    const option = document.createElement('option');
    option.value = value; option.textContent = label; option.selected = value === current;
    select.append(option);
  }
  const setScenario = async (value) => {
    await fetch('/__dev/mock/reset', { method: 'POST' });
    document.cookie = 'fusion_dev_scenario=' + value + '; Path=/; SameSite=Lax';
    document.cookie = 'fusion_preview_state=' + (['expired','none'].includes(value) ? value : 'active') + '; Path=/; SameSite=Lax';
  };
  select.addEventListener('change', async () => { await setScenario(select.value); location.reload(); });
  box.querySelectorAll('[data-open]').forEach((button) => button.addEventListener('click', async () => {
    const target = button.dataset.open;
    if (target === '/onboarding') { await setScenario('consent'); localStorage.setItem('user_logged_in', 'true'); location.assign('/dashboard'); return; }
    if (target === '/dashboard') localStorage.setItem('user_logged_in', 'true');
    if (target === '/admin') { localStorage.setItem('admin_logged_in', 'true'); localStorage.setItem('admin_role', 'admin'); localStorage.setItem('admin_name', 'Preview Admin'); }
    if (target.includes('devLogin=1')) { localStorage.removeItem('admin_logged_in'); localStorage.removeItem('admin_role'); localStorage.removeItem('admin_name'); location.assign('/admin'); return; }
    if (target === '/login') {
      localStorage.removeItem('user_logged_in');
      localStorage.setItem('last_login_email', box.querySelector('[data-quick-login]').dataset.demoEmail);
    }
    location.assign(target);
  }));
  box.querySelector('[data-quick-login]').addEventListener('click', (event) => {
    const email = event.currentTarget.dataset.demoEmail;
    localStorage.setItem('last_login_email', email);
    localStorage.setItem('user_logged_in', 'true');
    location.assign('/dashboard');
  });
  box.querySelector('[data-reset]').addEventListener('click', async () => {
    await fetch('/__dev/mock/reset', { method: 'POST' });
    for (const key of ['user_logged_in','admin_logged_in','admin_role','admin_name']) localStorage.removeItem(key);
    for (const key of ['fusion_dev_scenario','fusion_preview_state','fusion_preview_bypass']) document.cookie = key + '=; Path=/; Max-Age=0; SameSite=Lax';
    location.assign('/');
  });
})();
</script>`
}

function paymentPage(id) {
  return `<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Демо-счёт FusionOne</title><body style="margin:0;background:#101216;color:#f3f5fc;font:16px/1.5 system-ui,sans-serif"><main style="max-width:520px;margin:12vh auto;padding:24px;border:1px solid #354050;border-radius:20px;background:#1b1f25"><p style="color:#9bbcff">Локальная демонстрация</p><h1>Демо-счёт</h1><p>Это mock-платёж. Реального списания и выдачи VPN нет.</p><p>Заказ: ${id}</p><button id="complete" style="padding:12px 16px;border:0;border-radius:10px;background:#93c5fd;color:#111827;font-weight:700">Отметить как оплаченный (демо)</button><p><a style="color:#c1ddf8" href="/dashboard?section=billing">Вернуться в кабинет</a></p></main><script>document.querySelector('#complete').onclick=async()=>{await fetch('/__dev/mock/payment/${id}/confirm',{method:'POST'});location.assign('/dashboard?section=billing')};</script></body></html>`
}

function newMockState() {
  return {
    messages: clone(apiFixture('/api/user/support/messages')),
    orders: [],
    notifications: clone(apiFixture('/api/admin/notifications').scenarios),
    consented: false,
    onboarded: false,
    nextMessageID: 1100,
    nextOrderID: 1,
  }
}

function orderID(sequence) {
  return `00000000-0000-4000-8000-${String(sequence).padStart(12, '0')}`
}

function previewAmounts(body, state, grantRef = '') {
  const product = publicConfig.tariffs.find(
    (item) => item.id === body.product_ref,
  )
  const quantity = Math.max(1, Number(body.quantity) || 1)
  const included = Number(product?.included_devices || 0)
  const discountPercent =
    body.kind === 'ordinary_period'
      ? grantRef
        ? 20
        : state === 'active' && product?.id === 'quarter'
          ? 10
          : 0
      : 0
  let baseAmount = 0
  let extraAmount = 0
  if (body.kind === 'ordinary_period') {
    baseAmount = Math.round(Number(product?.price || 199) * 100)
    extraAmount =
      Math.max(0, quantity - included) *
      Math.round(Number(product?.extra_device_price || 0) * 100)
    if (discountPercent) {
      const total = Math.round(
        ((baseAmount + extraAmount) * (100 - discountPercent)) / 100,
      )
      extraAmount = Math.round((extraAmount * (100 - discountPercent)) / 100)
      baseAmount = total - extraAmount
    }
  } else if (body.kind === 'device_extension') {
    const expiresAt = fixtureProfile(state).user.expire_at
    const daysLeft = expiresAt
      ? Math.max(0, (Date.parse(expiresAt) - Date.now()) / 86400000)
      : 0
    extraAmount = Math.round(
      ((Number(product?.extra_device_price || 0) * 100 * daysLeft) /
        Number(product?.duration_days || 1)) *
        quantity,
    )
  } else if (body.kind === 'bypass_pack') {
    baseAmount = body.product_ref === 'bypass-10' ? 17900 : 9900
  }
  return {
    amount: baseAmount + extraAmount,
    baseAmount,
    extraAmount,
    discountPercent,
  }
}

function makeOrder(
  body,
  sequence,
  status = 'draft',
  state = 'active',
  grantRef = '',
) {
  const id = orderID(sequence)
  const kind = body.kind || 'ordinary_period'
  const quote = previewAmounts(body, state, grantRef)
  return {
    schema_version: 1,
    id,
    owner_ref: body.owner_ref || 'preview-owner',
    kind,
    status,
    currency: 'RUB',
    amount_minor: quote.amount,
    revision: 1,
    purchased: {
      snapshot_hash: 'b'.repeat(64),
      product_ref: body.product_ref || 'month',
      devices: Number(body.quantity) || 3,
      quoted_start: '2026-12-21T18:00:00.000Z',
      quoted_end: '2027-01-20T18:00:00.000Z',
    },
    allowed_actions:
      status === 'draft' ? ['pay'] : status === 'pending' ? ['resume'] : [],
    ...(status === 'pending' ? { payment_url: '' } : {}),
  }
}

export function mockProfile(mock, scenario) {
  const state =
    scenario === 'expired' || scenario === 'none' ? scenario : 'active'
  const profile = clone(fixtureProfile(state))
  if (state === 'active') profile.user.devices_count = activeDeviceLimit
  if (scenario === 'consent') {
    profile.user.onboarding_completed = false
    if (!mock.consented) profile.user.agreements_accepted = false
  }
  if (scenario === 'onboarding' && !mock.onboarded)
    profile.user.onboarding_completed = false
  return profile
}

export function mockWebConfig(scenario = 'active') {
  return { ...publicConfig, r1_checkout: scenario !== 'onboarding' }
}

export function createDevMockApiPlugin() {
  let mock = newMockState()
  const reset = () => {
    mock = newMockState()
  }

  return {
    name: 'fusion-dev-mock-api',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use(async (request, response, next) => {
        const url = new URL(request.url || '/', 'http://127.0.0.1:5173')
        const method = String(request.method || 'GET').toUpperCase()

        if (url.pathname === '/__dev/mock/reset' && method === 'POST') {
          reset()
          sendJson(response, { success: true, preview: true })
          return
        }

        const paymentConfirm = url.pathname.match(
          /^\/__dev\/mock\/payment\/([a-f0-9-]+)\/confirm$/i,
        )
        if (paymentConfirm && method === 'POST') {
          const order = mock.orders.find(
            (item) => item.id === paymentConfirm[1],
          )
          if (order)
            Object.assign(order, {
              status: 'fulfilled',
              access_state: 'ready',
              allowed_actions: [],
            })
          sendJson(response, { success: Boolean(order), preview: true })
          return
        }
        const paymentPageMatch = url.pathname.match(
          /^\/__dev\/mock-payment\/([a-f0-9-]+)$/i,
        )
        if (paymentPageMatch && method === 'GET') {
          response.statusCode = 200
          response.setHeader('content-type', 'text/html; charset=utf-8')
          response.setHeader('cache-control', 'no-store')
          response.end(paymentPage(paymentPageMatch[1]))
          return
        }

        if (
          url.pathname === '/logo.png' ||
          url.pathname === '/favicon.ico' ||
          url.pathname.startsWith('/api/web/pwa/')
        ) {
          response.statusCode = 204
          response.end()
          return
        }

        if (
          /^\/api\/(?:web|admin)\/guide-images\/[a-f0-9-]{36}$/i.test(
            url.pathname,
          ) &&
          method === 'GET'
        ) {
          response.statusCode = 200
          response.setHeader('content-type', 'image/svg+xml; charset=utf-8')
          response.setHeader('cache-control', 'no-store')
          response.end(
            '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 640 400"><rect width="640" height="400" fill="#20242c"/><rect x="48" y="48" width="544" height="304" rx="20" fill="#272d38" stroke="#414958"/></svg>',
          )
          return
        }

        if (!url.pathname.startsWith('/api/')) {
          if (
            url.pathname.startsWith('/payment/') ||
            url.pathname.startsWith('/tg/')
          ) {
            sendJson(
              response,
              { error: 'Mock endpoint unavailable', preview: true },
              404,
            )
            return
          }
          next()
          return
        }

        const requestedScenario = decodeURIComponent(
          cookie(request.headers.cookie || '', 'fusion_dev_scenario') ||
            cookie(request.headers.cookie || '', 'fusion_preview_state') ||
            'active',
        )
        const scenario = scenarioNames.has(requestedScenario)
          ? requestedScenario
          : 'active'
        const failureMode = scenario === 'error'
        const emptyMode = scenario === 'empty'
        if (failureMode) {
          sendJson(
            response,
            {
              error: 'preview_api_unavailable',
              message: 'Синтетическая ошибка DEV Mock API.',
            },
            503,
          )
          return
        }
        if (scenario === 'loading')
          await new Promise((resolve) => setTimeout(resolve, 1200))

        const state =
          scenario === 'expired' || scenario === 'none' ? scenario : 'active'
        const path = url.pathname

        if (method === 'POST' && path === '/api/auth/send-code') {
          sendJson(response, {
            success: true,
            preview: true,
            demo_code: '123456',
          })
          return
        }
        if (method === 'POST' && path === '/api/auth/verify') {
          sendJson(response, { success: true, preview: true })
          return
        }
        if (method === 'POST' && path === '/api/auth/telegram/miniapp') {
          sendJson(response, { success: true, preview: true })
          return
        }
        if (method === 'POST' && path === '/api/admin/login') {
          sendJson(response, {
            success: true,
            preview: true,
            id: 1,
            role: 'admin',
            name: 'Preview Admin',
          })
          return
        }
        if (
          method === 'POST' &&
          (path === '/api/auth/logout' || path === '/api/admin/logout')
        ) {
          sendJson(response, { success: true, preview: true })
          return
        }

        if (method === 'POST' && path === '/api/user/agreements/accept') {
          const body = await readJson(request)
          const source = body.source || 'web'
          if (
            !['web', 'miniapp'].includes(source) ||
            body.version !== publicConfig.legal_version
          ) {
            sendJson(
              response,
              {
                error:
                  body.version === publicConfig.legal_version
                    ? 'invalid_consent'
                    : 'legal_version_changed',
              },
              body.version === publicConfig.legal_version ? 400 : 409,
            )
            return
          }
          mock.consented = true
          sendJson(response, {
            success: true,
            trial_pending: false,
            preview: true,
          })
          return
        }
        if (method === 'POST' && path === '/api/user/onboarding/complete') {
          if (!mockProfile(mock, scenario).user.agreements_accepted) {
            sendJson(
              response,
              {
                error:
                  'Перед продолжением ознакомьтесь с документами и примите условия',
                code: 'agreements_required',
              },
              403,
            )
            return
          }
          mock.onboarded = true
          sendJson(response, { success: true, preview: true })
          return
        }
        if (method === 'POST' && path === '/api/user/promo') {
          const body = await readJson(request)
          sendJson(response, {
            success: true,
            preview: true,
            type:
              String(body.code || '').toUpperCase() === 'EXTRA7'
                ? 'days'
                : 'discount',
            value: String(body.code || '').toUpperCase() === 'EXTRA7' ? 7 : 10,
            grant: 'preview-promo-grant',
          })
          return
        }

        if (method === 'GET' && path === '/api/user/me') {
          sendJson(
            response,
            emptyMode
              ? emptyFixture(mockProfile(mock, scenario))
              : mockProfile(mock, scenario),
          )
          return
        }
        if (method === 'GET' && path === '/api/user/order-options') {
          sendJson(response, {
            schema_version: 1,
            owner_ref: 'preview-user-001',
            maximum_devices: 10,
            payments_available: true,
            conditions: {
              revision: '1',
              current:
                state === 'active'
                  ? {
                      id: 'quarter',
                      source_kind: 'paid',
                      devices: activeDeviceLimit,
                    }
                  : null,
            },
            offers: publicConfig.tariffs.map((offer) => ({
              id: offer.id,
              name: offer.name,
              duration_days: offer.duration_days,
              included_devices: offer.included_devices,
              base_minor: offer.price * 100,
              extra_device_price_minor: offer.extra_device_price * 100,
              description: `Демонстрационный тариф на ${offer.duration_days} дней.`,
            })),
            packages: [
              { id: 'bypass-5', bytes: '5000000000', price_minor: 9900 },
              { id: 'bypass-10', bytes: '10000000000', price_minor: 17900 },
            ],
            discounts: [{ ref: 'preview-discount-10', percent: 10 }],
          })
          return
        }
        if (method === 'POST' && path === '/api/user/orders/preview') {
          const body = await readJson(request)
          const quote = previewAmounts(
            body,
            state,
            request.headers['x-fusion-discount-grant'] || '',
          )
          sendJson(response, {
            schema_version: 1,
            owner_ref: 'preview-user-001',
            kind: body.kind,
            product_ref: body.product_ref,
            quantity: Number(body.quantity) || 1,
            amount_minor: quote.amount,
            base_amount_minor: quote.baseAmount,
            extra_devices_amount_minor: quote.extraAmount,
            currency: 'RUB',
            revision: 1,
            ...(quote.discountPercent
              ? { discount_percent: quote.discountPercent }
              : {}),
          })
          return
        }
        if (method === 'GET' && path === '/api/user/devices') {
          const sourceDevices =
            state === 'none' ? [] : apiFixture(path, state).devices
          const devices = sourceDevices.map((device, index) => ({
            ...device,
            revision: index + 1,
            retention_rank: index,
            registered_at: device.last_seen_at,
            state: 'registered',
          }))
          sendJson(
            response,
            emptyMode
              ? {
                  schema_version: 1,
                  owner_ref: 'preview-user-001',
                  limit: 0,
                  used: 0,
                  devices: [],
                  addon_available: false,
                }
              : {
                  schema_version: 1,
                  owner_ref: 'preview-user-001',
                  limit: state === 'none' ? 0 : activeDeviceLimit,
                  used: devices.length,
                  devices,
                  addon_available: state !== 'none',
                  next_at: '',
                  next_limit: 0,
                },
          )
          return
        }
        if (method === 'POST' && path === '/api/user/orders/quote') {
          const body = await readJson(request)
          const order = makeOrder(
            body,
            mock.nextOrderID++,
            'draft',
            state,
            request.headers['x-fusion-discount-grant'] || '',
          )
          mock.orders.push(order)
          sendJson(response, order)
          return
        }
        const orderPay = path.match(/^\/api\/user\/orders\/([a-f0-9-]+)\/pay$/i)
        if (method === 'POST' && orderPay) {
          const order = mock.orders.find((item) => item.id === orderPay[1])
          if (!order) {
            sendJson(response, { error: 'order_not_found' }, 404)
            return
          }
          const host = String(
            request.headers['x-forwarded-host'] ||
              request.headers.host ||
              'localhost',
          ).split(',')[0]
          Object.assign(order, {
            status: 'pending',
            payment_url: `https://${host}/__dev/mock-payment/${order.id}`,
            allowed_actions: ['resume'],
          })
          sendJson(response, order)
          return
        }
        const orderRead = path.match(/^\/api\/user\/orders\/([a-f0-9-]+)$/i)
        if (method === 'GET' && orderRead) {
          const order = mock.orders.find((item) => item.id === orderRead[1])
          sendJson(
            response,
            order || { error: 'order_not_found' },
            order ? 200 : 404,
          )
          return
        }
        if (method === 'GET' && path === '/api/user/orders') {
          sendJson(response, emptyMode ? [] : mock.orders)
          return
        }
        if (method === 'GET' && path === '/api/user/payments') {
          sendJson(
            response,
            emptyMode
              ? []
              : apiFixture(path, state).concat(
                  mock.orders
                    .filter((order) => order.status === 'fulfilled')
                    .map((order) => ({
                      id: order.id,
                      status: 'fulfilled',
                      target: order.kind,
                      amount: order.amount_minor / 100,
                      created_at: new Date().toISOString(),
                    })),
                ),
          )
          return
        }
        const paymentRead = path.match(/^\/api\/user\/payments\/([^/]+)$/)
        if (method === 'GET' && paymentRead) {
          const payment = apiFixture('/api/user/payments', state).find(
            (item) => item.id === decodeURIComponent(paymentRead[1]),
          )
          sendJson(
            response,
            payment || { error: 'payment_not_found' },
            payment ? 200 : 404,
          )
          return
        }
        if (method === 'GET' && path === '/api/user/link/telegram') {
          sendJson(response, { linked: false, link: '' })
          return
        }
        if (method === 'GET' && path === '/api/user/bypass') {
          const emptyTraffic =
            emptyMode ||
            cookie(request.headers.cookie || '', 'fusion_preview_bypass') ===
              'empty'
          sendJson(response, {
            enabled: true,
            remaining_bytes: emptyTraffic ? 0 : 7_500_000_000,
            used_bytes: emptyTraffic ? 10_000_000_000 : 2_500_000_000,
            purchased_bytes: 10_000_000_000,
            packages: [
              {
                id: 'preview-bypass-5gb',
                name: '5 ГБ',
                traffic_bytes: 5_000_000_000,
                price: 99,
                is_active: true,
              },
            ],
          })
          return
        }
        if (method === 'GET' && path === '/api/user/support/messages') {
          sendJson(response, emptyMode ? [] : mock.messages)
          return
        }
        if (method === 'GET' && path === '/api/user/support/state') {
          const latest = mock.messages.at(-1)
          sendJson(
            response,
            emptyMode
              ? {
                  unread_count: 0,
                  latest_message_id: 0,
                  last_message: '',
                  last_sender_type: '',
                  ticket_status: 'closed',
                  ticket_id: '',
                }
              : {
                  unread_count: latest?.sender_type === 'user' ? 1 : 0,
                  latest_message_id: latest?.id || 0,
                  last_message: latest?.text || '',
                  last_sender_type: latest?.sender_type || '',
                  ticket_status: 'open',
                  ticket_id: 'ticket-preview-1',
                },
          )
          return
        }
        if (method === 'POST' && path === '/api/user/support/messages') {
          const body = await readJson(request)
          const message = {
            id: mock.nextMessageID++,
            ticket_id: 'ticket-preview-1',
            sender_type: 'user',
            sender_id: 'preview-user-001',
            sender_name: 'Андрей',
            text: body.text || 'Демо-вложение',
            created_at: new Date().toISOString(),
          }
          mock.messages.push(message)
          sendJson(response, { success: true, preview: true, message })
          return
        }
        if (method === 'POST' && path === '/api/admin/support/reply') {
          const body = await readJson(request)
          const message = {
            id: mock.nextMessageID++,
            ticket_id: 'ticket-preview-1',
            sender_type: 'admin',
            sender_id: '1',
            sender_name: 'Поддержка',
            text: body.text || 'Демо-вложение',
            created_at: new Date().toISOString(),
          }
          mock.messages.push(message)
          sendJson(response, { success: true, preview: true, message })
          return
        }

        if (method === 'GET' && path === '/api/admin/notifications') {
          const value = apiFixture(path, state, url.searchParams)
          sendJson(
            response,
            emptyMode
              ? {
                  ...value,
                  scenarios: [],
                  history: [],
                  metrics: {
                    sent: 0,
                    pending: 0,
                    failed: 0,
                    clicked: 0,
                    converted: 0,
                    marketing_subscribers: 0,
                  },
                }
              : { ...value, scenarios: mock.notifications },
          )
          return
        }
        if (method === 'PUT' && path === '/api/admin/notifications/scenarios') {
          const body = await readJson(request)
          if (!Array.isArray(body.scenarios)) {
            sendJson(response, { error: 'invalid_scenarios' }, 400)
            return
          }
          mock.notifications = clone(body.scenarios)
          sendJson(response, {
            success: true,
            preview: true,
            revision: 'preview-notifications-v1',
          })
          return
        }
        if (
          method === 'GET' &&
          path === '/api/admin/operations' &&
          url.searchParams.get('view') === 'finance'
        ) {
          const value = apiFixture(path, state, url.searchParams)
          sendJson(response, {
            ...value,
            data_scope: 'synthetic',
            real_paying_accounts: 0,
          })
          return
        }
        if (
          method === 'POST' &&
          path === '/api/admin/operations' &&
          url.searchParams.get('view') === 'finance_settings'
        ) {
          const body = await readJson(request)
          sendJson(response, {
            ...body,
            revision: 'preview-finance-v2',
            effective_at: new Date().toISOString(),
            preview: true,
          })
          return
        }
        if (method === 'GET' && path === '/api/admin/trial-switch') {
          sendJson(response, { enabled: false, revision: 'preview-trial-v1' })
          return
        }

        if (method === 'POST' && path === '/api/admin/guide-images') {
          sendJson(response, {
            success: true,
            preview: true,
            id: '20000000-0000-4000-8000-000000000003',
            revision: '1',
            url: '/api/admin/guide-images/20000000-0000-4000-8000-000000000003',
            size: 1024,
          })
          return
        }
        if (method === 'POST' && path === '/api/admin/logo') {
          sendJson(response, {
            success: true,
            preview: true,
            revision: 'preview-logo-v1',
          })
          return
        }

        if (method === 'GET') {
          const value =
            path === '/api/user/devices/cancel'
              ? {
                  can_schedule: true,
                  current_limit: activeDeviceLimit,
                  fixed_target_limit: 0,
                  period_id: 'preview-period',
                  period_revision: 1,
                  anchor_version: 1,
                  registry_hash: 'preview-device-registry',
                  effective_at: '2027-03-09T12:00:00.000Z',
                  plan: {
                    revision: 1,
                    period_id: 'preview-period',
                    target_limit: 4,
                    registry_hash: 'preview-device-registry',
                    keep_device_ids: [
                      'device-iphone',
                      'device-macbook',
                      'device-pixel',
                    ],
                  },
                  devices: apiFixture('/api/user/devices', state).devices,
                }
              : path === '/api/admin/trial-switch'
                ? { enabled: false, revision: 'preview-trial-v1' }
                : path === '/api/web/config'
                  ? mockWebConfig(scenario)
                  : apiFixture(path, state, url.searchParams)
          if (value !== undefined) {
            sendJson(response, emptyMode ? emptyFixture(value) : value)
            return
          }
          sendJson(
            response,
            { error: 'Fixture endpoint unavailable', path, preview: true },
            404,
          )
          return
        }

        if (
          method === 'POST' ||
          method === 'PUT' ||
          method === 'PATCH' ||
          method === 'DELETE'
        ) {
          if (path === '/api/admin/operations' && method === 'POST') {
            const body = await readJson(request)
            sendJson(response, {
              success: true,
              preview: true,
              state: body.command_id ? 'preview_only' : 'updated',
            })
            return
          }
          sendJson(response, {
            success: true,
            preview: true,
            revision: 'preview-v1',
          })
          return
        }

        sendJson(
          response,
          { error: 'Fixture endpoint unavailable', path, preview: true },
          404,
        )
      })
    },
    transformIndexHtml(html) {
      const telegram = `<script>window.Telegram={WebApp:{initData:'dev-mock-init-data',initDataUnsafe:{user:{id:10001,first_name:'Андрей',username:'andrey_preview'}},platform:'web',ready(){},expand(){},setHeaderColor(){},setBackgroundColor(){},onEvent(){},offEvent(){},BackButton:{show(){},hide(){},onClick(){},offClick(){}},close(){}}};</script>`
      return html
        .replace(
          /\s*<script[^>]+src=["']https:\/\/telegram\.org\/js\/telegram-web-app\.js["'][^>]*><\/script>/i,
          '',
        )
        .replace('</head>', `${telegram}</head>`)
        .replace('</body>', `${mockToolbar()}</body>`)
    },
  }
}
