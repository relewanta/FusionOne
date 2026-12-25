import api from '../client.js'
import { webApi } from './public.js'

export const userApi = {
  unbindRegisteredDevice: (id, request) =>
    api.post(`/user/devices/${encodeURIComponent(id)}/unbind`, request),
  getOrderOptions: () => api.get('/user/order-options'),
  getOrders: () => api.get('/user/orders'),
  getCurrentSubscriptionOrder: () =>
    api.get('/user/orders/current-subscription'),
  getOrder: (id) => api.get(`/user/orders/${encodeURIComponent(id)}`),
  checkOrderPayment: (id) =>
    api.post(`/user/orders/${encodeURIComponent(id)}/check-payment`),
  quoteOrder: (selection, channel, grant = '', intent) =>
    api.post('/user/orders/quote', selection, {
      headers: {
        'X-Fusion-Channel': channel,
        ...(grant ? { 'X-Fusion-Discount-Grant': grant } : {}),
        ...(intent
          ? {
              'Idempotency-Key': intent.key,
              'X-Fusion-Payment-Method': String(intent.method),
              'X-Fusion-Amount-Minor': String(intent.amount),
            }
          : {}),
      },
    }),
  previewOrder: (selection, grant = '') =>
    api.post('/user/orders/preview', selection, {
      headers: grant ? { 'X-Fusion-Discount-Grant': grant } : {},
    }),
  openOrder: (id, hash) =>
    api.post(`/user/orders/${encodeURIComponent(id)}/pay`, null, {
      headers: { 'If-Match': hash },
    }),
  syncNotificationTimezone: (timezone) =>
    api.post('/user/notifications/timezone', { timezone }),
  getNotificationPreferences: () => api.get('/user/notifications'),
  saveNotificationPreferences: (data) => api.put('/user/notifications', data),
  recordNotificationOpen: (token) =>
    api.post('/user/notifications/open', { token }),
  getPayments: () => api.get('/user/payments'),
  rotateSubscription: () =>
    api.post('/user/subscription/rotate', { confirm: true }),
  getPayment: (id) => api.get(`/user/payments/${encodeURIComponent(id)}`),
  getBypass: (options) => api.get('/user/bypass', options),
  buyBypass: async (packageId) => {
    const { data: options } = await api.get('/user/order-options')
    const { data: quote } = await api.post('/user/orders/quote', {
      schema_version: 1,
      owner_ref: options.owner_ref,
      kind: 'bypass_pack',
      product_ref: packageId,
      quantity: 1,
      currency: 'RUB',
      revision: Number(options.conditions.revision),
    })
    return api.post(`/user/orders/${encodeURIComponent(quote.id)}/pay`, null, {
      headers: { 'If-Match': quote.purchased.snapshot_hash },
    })
  },
  getMe: (options) => api.get('/user/me', options),
  completeOnboarding: () => api.post('/user/onboarding/complete'),
  getTelegramLink: () => api.get('/user/link/telegram'),
  // devices — выбранное число устройств (слайдер в Mini App); без него сервер продлевает с текущим лимитом
  pay: async (tariffId, devices) => {
    const { data: options } = await api.get('/user/order-options')
    const { data: quote } = await api.post('/user/orders/quote', {
      schema_version: 1,
      owner_ref: options.owner_ref,
      kind: 'ordinary_period',
      product_ref: tariffId,
      quantity: Number(devices || 3),
      currency: 'RUB',
      revision: Number(options.conditions.revision),
    })
    return api.post(`/user/orders/${encodeURIComponent(quote.id)}/pay`, null, {
      headers: { 'If-Match': quote.purchased.snapshot_hash },
    })
  },
  sendEmailLinkCode: (email) => api.post('/user/email/send-code', { email }),
  verifyEmailLink: (email, code) =>
    api.post('/user/email/verify', { email, code }),
  applyPromo: (code) => api.post('/user/promo', { code }),
  getDevices: (options) => api.get('/user/devices', options),
  buyDevice: async () => {
    const { data: options } = await api.get('/user/order-options')
    const current = options.conditions?.current
    if (!current?.id)
      throw new Error('Нет активной подписки для добавления устройства')
    const { data: quote } = await api.post('/user/orders/quote', {
      schema_version: 1,
      owner_ref: options.owner_ref,
      kind: 'device_extension',
      product_ref: current.id,
      quantity: 1,
      currency: 'RUB',
      revision: Number(options.conditions.revision),
    })
    return api.post(`/user/orders/${encodeURIComponent(quote.id)}/pay`, null, {
      headers: { 'If-Match': quote.purchased.snapshot_hash },
    })
  },
  getDeviceDecrease: () => api.get('/user/devices/cancel'),
  cancelDeviceSlot: (selection) => api.post('/user/devices/cancel', selection),
  deleteDevice: (id, revision) =>
    api.post(`/user/devices/${encodeURIComponent(id)}/unbind`, {
      command_id: crypto.randomUUID(),
      expected_revision: revision,
    }),
  getSupportMessages: (before) =>
    api.get('/user/support/messages' + (before ? '?before_id=' + before : '')),
  getSupportState: () => api.get('/user/support/state'),
  readSupport: (throughId) =>
    api.post('/user/support/read', { through_id: throughId }),
  sendSupportMessage: (
    data,
    isMultipart = false,
    requestID,
    onUploadProgress,
  ) => {
    if (isMultipart) {
      return api.post('/user/support/messages', data, {
        timeout: 195000,
        onUploadProgress,
        headers: {
          'Content-Type': 'multipart/form-data',
          ...(requestID ? { 'Idempotency-Key': requestID } : {}),
        },
      })
    }
    return api.post('/user/support/messages', data, {
      headers: requestID ? { 'Idempotency-Key': requestID } : {},
    })
  },
  // ДОБАВЛЕНО: Принятие правил и получение стартового бонуса
  acceptAgreements: (version, source = 'web') =>
    api.post('/user/agreements/accept', { version, source }).catch((error) => {
      // A conflict makes the cached legal version stale for both shells.
      // Invalidate before their existing error/reload path asks for config.
      if (error.status === 409) webApi.invalidateConfig()
      throw error
    }),
}
