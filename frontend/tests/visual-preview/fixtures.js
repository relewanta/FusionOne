const now = '2026-12-09T12:00:00.000Z'

const devices = [
  { id: 'device-iphone', name: 'iPhone 15', Name: 'iPhone 15', HWID: 'iphone15-preview-hwid', platform: 'iOS', last_seen_at: '2026-12-09T10:30:00.000Z', revision: 'd1' },
  { id: 'device-macbook', name: 'MacBook Air', Name: 'MacBook Air', HWID: 'macbook-preview-hwid', platform: 'macOS', last_seen_at: '2026-12-08T18:12:00.000Z', revision: 'd1' },
  { id: 'device-pixel', name: 'Pixel 9', Name: 'Pixel 9', HWID: 'pixel9-preview-hwid', platform: 'Android', last_seen_at: '2026-12-07T09:20:00.000Z', revision: 'd1' },
]

const payments = [
  { id: 'pay-preview-2026-12', status: 'fulfilled', target: 'subscription', amount: 599, created_at: '2026-12-01T10:00:00.000Z' },
  { id: 'pay-preview-2026-09', status: 'paid', target: 'subscription', amount: 199, created_at: '2026-09-01T10:00:00.000Z' },
  { id: 'pay-preview-2026-08', status: 'pending', target: 'subscription', amount: 199, pay_url: 'https://example.test/preview-invoice', created_at: '2026-08-01T10:00:00.000Z' },
]

const supportMessages = [
  { id: 1001, ticket_id: 'ticket-preview-1', sender_type: 'user', sender_id: 'preview-user-001', sender_name: 'Андрей', text: 'Здравствуйте! Помогите подключить ноутбук.', created_at: '2026-12-09T09:20:00.000Z' },
  { id: 1002, ticket_id: 'ticket-preview-1', sender_type: 'admin', sender_id: '1', sender_name: 'Поддержка', text: 'Здравствуйте! Сейчас пришлём инструкцию для macOS.', created_at: '2026-12-09T09:26:00.000Z' },
  { id: 1003, ticket_id: 'ticket-preview-1', sender_type: 'user', sender_id: 'preview-user-001', sender_name: 'Андрей', text: 'Спасибо, жду.', created_at: '2026-12-09T09:31:00.000Z' },
]

// Stable, synthetic admin data keeps every management screen useful in the
// local visual preview. These values never reach the production API.
const squadIDs = [
  '10000000-0000-4000-8000-000000000001',
  '10000000-0000-4000-8000-000000000002',
  '10000000-0000-4000-8000-000000000003',
]
const guideImages = [
  {
    id: '20000000-0000-4000-8000-000000000001',
    revision: '1',
    url: '/api/web/guide-images/20000000-0000-4000-8000-000000000001',
    size: 184320,
    created_at: '2026-12-08T11:30:00.000Z',
    used_in: [{ slug: 'connect-device', title: 'Подключение устройства' }],
  },
  {
    id: '20000000-0000-4000-8000-000000000002',
    revision: '1',
    url: '/api/web/guide-images/20000000-0000-4000-8000-000000000002',
    size: 248832,
    created_at: '2026-12-07T15:10:00.000Z',
    used_in: [],
  },
]
const promoCodes = [
  {
    code: 'WELCOME10', promo_type: 'discount', reward_value: 10,
    current_uses: 24, max_uses: 100, expires_at: '2027-01-31T23:59:00.000Z',
    only_new: true, tariff_ids: ['month', 'quarter'], revision: '1', is_active: true,
  },
  {
    code: 'EXTRA7', promo_type: 'days', reward_value: 7,
    current_uses: 8, max_uses: 50, expires_at: '2027-02-28T23:59:00.000Z',
    only_new: false, tariff_ids: [], revision: '1', is_active: true,
  },
]
const notificationScenarioIDs = [
  'expiry_72h', 'expiry_24h', 'expiry_3h', 'expired', 'trial_3h',
  'trial_expired', 'purchase_first', 'purchase_renewal', 'purchase_device',
  'purchase_traffic', 'bypass_low', 'setup_help', 'winback',
]
const notificationScenarios = notificationScenarioIDs.map((id, index) => ({
  id,
  enabled: index < 4 || id.startsWith('purchase_'),
  hours: ({ expiry_72h: 72, expiry_24h: 24, expiry_3h: 3, trial_3h: 3, setup_help: 24, winback: 168 })[id] || 0,
  body: id.startsWith('purchase_')
    ? 'Оплата получена. Доступ активен до {date}.'
    : 'Напоминаем: доступ действует до {date}. Осталось трафика: {remaining_gb} ГБ.',
  button: 'Открыть кабинет',
  action: 'billing',
}))
const operationsSummary = {
  schema_version: 1,
  preview: true,
  user_id: '11111111-1111-4111-8111-111111111111',
  order_id: '22222222-2222-4222-8222-222222222222',
  attempt_id: '33333333-3333-4333-8333-333333333333',
  reference: 'provider-case-verified-01',
  request_id: '44444444-4444-4444-8444-444444444444',
  identity_id: '55555555-5555-4555-8555-555555555555',
  amount_minor: '59900',
  scope: 'ordinary_period',
  actions: [
    'retry_paid',
    'refund_request',
    'refund_confirm',
    'resolve_invoice',
    'resolve_no_charge',
    'retry_projection',
    'sales_change',
  ],
  pending_activations: 2,
  pending_vpn_sync: 2,
  pending_notifications: 3,
  pending_support_notifications: 1,
  unknown_checkouts: 1,
  unknown_attempts: [
    { id: 'preview-invoice-unknown-01', amount: 599, provider: 'Platega', user_id: 'preview-user-001' },
  ],
  projections: [
    {
      identity_id: 'preview-identity-conflict-01', user_id: 'preview-user-001',
      mode: 'ordinary', phase: 'unknown', applied_generation: '4', desired_generation: '5',
      check_status: 'state_conflict', last_safe_error: 'native_panel_state_conflict',
      attempt_id: 'preview-vpn-attempt-01', attempt_started_at: '2026-12-09T10:34:00.000Z',
      before: { enabled: false, devices: 1 }, requested: { enabled: true, devices: 3 },
      current: { enabled: false, devices: 1 },
    },
    {
      identity_id: 'preview-identity-sync-02', user_id: 'preview-user-001',
      mode: 'bypass', phase: 'inflight', applied_generation: '2', desired_generation: '3',
      check_status: 'previous_state_confirmed', last_safe_error: 'native_target_not_observed',
      attempt_id: 'preview-vpn-attempt-02', attempt_started_at: '2026-12-09T11:42:00.000Z',
      next_check_at: '2026-12-09T12:05:00.000Z',
      before: { enabled: true, traffic_limit_bytes: 5000000000 },
      requested: { enabled: true, traffic_limit_bytes: 10000000000 },
      current: { enabled: true, traffic_limit_bytes: 5000000000 },
    },
  ],
  orders: [
    {
      id: '22222222-2222-4222-8222-222222222222', user_id: '11111111-1111-4111-8111-111111111111',
      attempt_id: '33333333-3333-4333-8333-333333333333', kind: 'period', state: 'access_pending',
      attempt_state: 'confirmed', amount_minor: '59900', provider_status: 'confirmed',
      created_at: '2026-12-09T10:15:00.000Z',
    },
    {
      id: 'preview-order-unknown-02', user_id: 'preview-user-001',
      attempt_id: 'preview-payment-attempt-02', kind: 'device_extension', state: 'unknown',
      attempt_state: 'unknown', amount_minor: '9900', provider_status: 'unknown',
      created_at: '2026-12-09T11:05:00.000Z',
    },
  ],
  refunds: [
    {
      id: '44444444-4444-4444-8444-444444444444', user_id: '11111111-1111-4111-8111-111111111111',
      order_id: '22222222-2222-4222-8222-222222222222',
      attempt_id: '33333333-3333-4333-8333-333333333333', amount_minor: '19900',
      state: 'requested', created_at: '2026-12-09T11:12:00.000Z',
    },
  ],
  sales: [
    { Scope: 'ordinary_period', Mode: 'open', Reason: 'normal', Revision: '4', Actor: 'preview-admin', ChangedAt: '2026-12-08T16:00:00.000Z' },
    { Scope: 'bypass_pack', Mode: 'open', Reason: 'normal', Revision: '2', Actor: 'preview-admin', ChangedAt: '2026-12-08T16:00:00.000Z' },
  ],
  inbound_events: [
    { occurred_at: '2026-12-09T09:45:00.000Z', state: 'drift', reason: 'membership_snapshot_mismatch', policy_hash: 'preview-policy-07' },
  ],
  revokes: [
    { command_id: 'preview-revoke-command-01', user_id: 'preview-user-001', requested_at: '2026-12-09T08:20:00.000Z' },
  ],
}
const financeSettings = {
  revision: '1', effective_at: '2026-12-01T00:00:00.000Z', platega_fee_bps: 700,
  expenses: [
    { id: '30000000-0000-4000-8000-000000000001', label: 'Серверы', amount_minor: '72000', cadence: 'monthly', enabled: true },
    { id: '30000000-0000-4000-8000-000000000002', label: 'Panel', amount_minor: '15000', cadence: 'monthly', enabled: true },
  ],
}

export function fixtureProfile(state = 'active') {
  const active = state === 'active'
  const expired = state === 'expired'
  const hasSubscription = active || expired
  const expireAt = active ? '2027-03-09T12:00:00.000Z' : expired ? '2026-11-09T12:00:00.000Z' : ''
  return {
    has_active_vpn: active,
    has_bought: hasSubscription,
    status_text: active ? 'Активна' : expired ? 'Истекла' : 'Нет подписки',
    days_left: active ? 90 : 0,
    user: {
      id: 'preview-user-001',
      name: 'Андрей Иванов',
      email: 'andrey@example.test',
      tg_username: 'andrey_preview',
      agreements_accepted: true,
      onboarding_completed: true,
      devices_count: hasSubscription ? 3 : 0,
      tariff_id: hasSubscription ? 'quarter' : '',
      expire_at: expireAt,
      subscription_url: active ? 'https://example.test/preview-subscription' : '',
      active_discount: 10,
      discount_tariff_ids: ['quarter'],
    },
    trial_pending: false,
  }
}

export const publicConfig = {
  app_name: 'КАЛИТКА VPN',
  support_channel: 'web',
  support_username: 'fusion_preview_support',
  landing_faq_text: '',
  account_faq_enabled: true,
  account_faq_text: 'Как подключить устройство? Откройте раздел «Настройка» и выберите платформу.',
  legal_version: 'a'.repeat(64),
  documents_ready: true,
  r1_checkout: true,
  terms_url: `/api/public/legal/${'a'.repeat(64)}/terms`,
  privacy_url: `/api/public/legal/${'a'.repeat(64)}/privacy`,
  trial_enabled: false,
  tariffs: [
    { id: 'month', name: '1 месяц', duration_days: 30, price: 199, included_devices: 3, extra_device_price: 50, is_active: true, sort_order: 1, revision: '1', squad_uuids: ['10000000-0000-4000-8000-000000000001'] },
    { id: 'quarter', name: '3 месяца', duration_days: 90, price: 599, included_devices: 3, extra_device_price: 50, is_active: true, sort_order: 2, revision: '1', squad_uuids: ['10000000-0000-4000-8000-000000000001'] },
    { id: 'year', name: '12 месяцев', duration_days: 365, price: 1990, included_devices: 5, extra_device_price: 40, is_active: true, sort_order: 3, revision: '1', squad_uuids: ['10000000-0000-4000-8000-000000000001'] },
  ],
  vpn_apps: [
    { id: 'happ', name: 'Happ', links: { android: 'https://example.test/happ-android', ios: 'https://example.test/happ-ios' } },
    { id: 'v2raytun', name: 'v2rayTun', links: { android: 'https://example.test/v2raytun-android', ios: 'https://example.test/v2raytun-ios' } },
  ],
}

export function apiFixture(pathname, state = 'active', searchParams = new URLSearchParams()) {
  const profile = fixtureProfile(state)
  if (pathname === '/api/auth/telegram/miniapp') return { success: true }
  if (pathname === '/api/admin/me') return { id: 1, login: 'preview-admin', name: 'Preview Admin', role: 'admin' }
  if (pathname === '/api/admin/settings') return { ...publicConfig, revision: 'preview-settings-v1', storage_backend: 'local', vpn_apps: publicConfig.vpn_apps }
  if (pathname === '/api/web/config') return publicConfig
  if (pathname === '/api/public/pricing') return { pricing: { currency: 'RUB', period_days: 30, period_seconds: 2592000, included_devices: 3, base_minor: 19900, extra_place_minor: 5000 }, devices: 3, amount_minor: 19900 }
  if (pathname === '/api/web/guides') return { app_name: publicConfig.app_name, articles: [{ slug: 'connect-device', title: 'Подключение устройства', summary: 'Как добавить телефон или компьютер.', category: 'Начало работы' }] }
  if (pathname === '/api/web/guides/connect-device') return { slug: 'connect-device', title: 'Подключение устройства', summary: 'Как добавить телефон или компьютер.', category: 'Начало работы', body: 'Откройте раздел «Настройка», выберите платформу и следуйте шагам на экране.', published: true }
  const legalMatch = pathname.match(/^\/api\/public\/legal\/([a-f0-9]{64})\/(terms|rules|privacy)$/)
  if (legalMatch?.[1] === publicConfig.legal_version) return `Демонстрационный документ «${legalMatch[2]}» для локального предпросмотра. Не является юридическим документом.`
  if (pathname === '/api/user/me') return profile
  if (pathname === '/api/user/devices') return { devices: state === 'none' ? [] : devices, limit: state === 'none' ? 0 : 3 }
  if (pathname === '/api/user/payments') return payments
  if (pathname === '/api/user/support/messages') return supportMessages
  if (pathname === '/api/user/support/state') return { unread_count: 1, latest_message_id: 1003, last_message: supportMessages[2].text, last_sender_type: 'user', ticket_status: 'open', ticket_id: 'ticket-preview-1' }
  if (pathname === '/api/user/bypass') return { enabled: true, remaining_bytes: 7_500_000_000, used_bytes: 2_500_000_000, purchased_bytes: 10_000_000_000, packages: [] }
  if (pathname === '/api/user/order-options') return { owner_ref: 'preview-owner', conditions: { revision: '1', current: state === 'active' ? { id: 'quarter' } : null } }
  if (pathname === '/api/user/orders') return []
  if (pathname === '/api/user/notifications') return {
    reminders: true,
    traffic: true,
    support: true,
    marketing: false,
    timezone: 'Europe/Moscow',
    quiet_hours: false,
    quiet_start: 22,
    quiet_end: 8,
    revision: 1,
  }
  if (pathname === '/api/admin/stats') return { total_users: 1248, active_users: 876, total_revenue: 248600, day: { revenue: 8200, revenue_diff: 4, users: 18, users_diff: 2 }, month: { revenue: 248600, revenue_diff: 12, users: 1248, users_diff: 57 }, half_year: { revenue: 1097000, revenue_diff: 8, users: 1248, users_diff: 182 }, year: { revenue: 2184000, revenue_diff: 15, users: 1248, users_diff: 310 } }
  if (pathname === '/api/admin/users') return { data: [{ id: 'preview-user-001', username: 'andrey_preview', email: 'andrey@example.test', telegram_id: '10001', is_active: profile.has_active_vpn, devices: profile.user.devices_count, expire_at: profile.user.expire_at }], total: 1, page: 1 }
  if (pathname === '/api/admin/support/tickets') return [{ id: 'ticket-preview-1', user_id: 'preview-user-001', tg_username: 'andrey_preview', user_name: 'Андрей Иванов', subject: 'Подключение ноутбука', status: 'open', devices: profile.user.devices_count, unread_count: 1, updated_at: now, last_message: supportMessages[2].text, last_sender_type: 'user' }]
  if (pathname === '/api/admin/support/templates') return [{ id: 1, revision: 'preview-template-v1', title: 'Инструкция для macOS', text: 'Откройте раздел «Настройка» и выберите macOS.' }]
  if (pathname === '/api/admin/support/messages') return supportMessages
  if (pathname === '/api/admin/support/notes') return [{ id: 'note-preview-1', text: 'Предпочитает получать инструкции для macOS.', created_at: '2026-12-08T16:40:00.000Z', author: 'Preview Admin' }]
  if (pathname === '/api/admin/user_history') return [{ id: 'history-preview-1', type: 'subscription', description: 'Оплачена подписка на 3 месяца', amount: 599, created_at: '2026-12-01T10:00:00.000Z' }]
  if (pathname === '/api/admin/audit') return { data: [{ id: 'audit-preview-1', action: 'settings.updated', actor: 'preview-admin', created_at: '2026-12-09T10:15:00.000Z', summary: 'Обновлены настройки уведомлений' }], next_before: '' }
  if (pathname === '/api/admin/tariffs') return publicConfig.tariffs
  if (pathname === '/api/admin/squads') return squadIDs.map((id, index) => ({ id, name: ['Основные серверы', 'DPI обход', 'Резервные серверы'][index] }))
  if (pathname === '/api/admin/bypass') return {
    config: { enabled: true, squad_ids: [squadIDs[1]], revision: '1' },
    packages: [
      { id: 'bypass-5', name: '5 ГБ', traffic_bytes: 5_000_000_000, price: 99, is_active: true, revision: '1' },
      { id: 'bypass-10', name: '10 ГБ', traffic_bytes: 10_000_000_000, price: 179, is_active: true, revision: '1' },
      { id: 'bypass-25', name: '25 ГБ', traffic_bytes: 25_000_000_000, price: 349, is_active: false, revision: '1' },
    ],
  }
  if (pathname === '/api/admin/team') return [{ id: 1, name: 'Preview Admin', login: 'preview-admin', role: 'admin' }]
  if (pathname === '/api/admin/security') return { mfa_enabled: true, revision: '1' }
  if (pathname === '/api/admin/guide-images') return { images: guideImages, bytes: guideImages.reduce((sum, image) => sum + image.size, 0), limit_bytes: 536870912, limit_count: 2000 }
  if (pathname === '/api/admin/automations') return [
    { id: 'automation-preview-1', name: 'Вернуть клиента через месяц', condition_value: 30, action_value: 7, daily_limit_days: 70, account_limit_days: 14, notification_text: 'Для вас доступен бонус на 7 дней.', is_active: true, revision: '1' },
    { id: 'automation-preview-2', name: 'Напомнить о продлении', condition_value: 7, action_value: 3, daily_limit_days: 30, account_limit_days: 7, notification_text: 'Продлите подписку, чтобы сохранить доступ.', is_active: false, revision: '1' },
  ]
  if (pathname === '/api/admin/payment-cases') return {
    preview: true,
    items: [
      {
        id: 'preview-payment-event-01', transaction_id: 'preview-transaction-01',
        status: 'pending', reason: 'provider_case_requires_review', amount_minor: 59900,
        currency: 'RUB', user_id: '11111111-1111-4111-8111-111111111111', order_id: '22222222-2222-4222-8222-222222222222',
      },
    ],
    next_cursor: '',
  }
  if (pathname === '/api/admin/operations') {
    if (searchParams.get('view') === 'finance_settings') return financeSettings
    if (searchParams.get('view') === 'finance') {
      const from = searchParams.get('from') || '2026-12-01T00:00:00Z'
      const to = searchParams.get('to') || '2026-12-10T00:00:00Z'
      return {
        schema_version: 1, currency: 'RUB', timezone: 'UTC', from, to,
        as_of: now, statement_reconciliation: 'UNRECONCILED',
        gross_collected_minor: '24860000', confirmed_refunds_minor: '19900',
        paid_less_refunds_minor: '24840100', unclassified_adjustments_minor: '0',
        pending_refund_minor: '0', net_collected_minor: '24840100', fees_minor: null,
        net_settlement_minor: null, active_paid_accounts: 876, active_trial_accounts: 0,
        future_paid_periods: 94, future_paid_seconds: '8121600', outstanding_paid_bytes: '0',
        settings: financeSettings, data_scope: 'real', real_paying_accounts: 876,
        estimated_fees_minor: '1740200', estimated_expenses_minor: '87000', estimated_balance_minor: '22982900',
      }
    }
    return operationsSummary
  }
  if (pathname === '/api/admin/notifications') return {
    scenarios: notificationScenarios,
    history: [{ key: 'notification-preview-1', kind: 'expiry_72h', status: 'sent', user: 'Андрей Иванов', user_id: 'preview-user-001', created_at: '2026-12-08T09:00:00.000Z', body: 'Напоминаем: доступ действует до 12.12.2026.', attempts: 1, clicked: true, converted: false }],
    metrics: { sent: 124, pending: 3, failed: 1, clicked: 42, converted: 8, marketing_subscribers: 318 },
    revision: 'preview-notifications-v1', has_more: false,
  }
  if (pathname === '/api/admin/promocodes') return promoCodes
  if (pathname === '/api/admin/mailings') return [{ id: 18, text: 'Новые инструкции по подключению уже доступны в кабинете.', created_at: '2026-12-08T12:00:00.000Z', status: 'sent', sent: 318, blocked: 4 }]
  return undefined
}
