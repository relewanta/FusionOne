import api from '../client.js'
import { webApi } from './public.js'

const refreshPublicConfig = (response) => {
  webApi.invalidateConfig()
  return response
}

export const adminNotificationsApi = {
  get: (params = {}) => api.get('/admin/notifications', { params }),
  save: (scenarios, revision) =>
    api.put('/admin/notifications/scenarios', {
      scenarios,
      expected_revision: revision,
    }),
}

export const adminUsersApi = {
  getUsers: (params = {}) => {
    const q = encodeURIComponent(params.q || '')
    const page = params.page || 1
    const limit = params.limit || 20
    return api.get(
      `/admin/users?q=${q}&page=${page}&limit=${limit}&status=${encodeURIComponent(params.status || 'all')}`,
    )
  },
  getUserHistory: (userId) => api.get(`/admin/user_history?user_id=${userId}`),
  addDays: (data) => api.post('/admin/add_days', data),
  setDevices: (data) => api.post('/admin/set_devices', data),
}

export const adminTariffsApi = {
  getTariffs: () => api.get('/admin/tariffs'),
  publishTariff: (id, expectedRevision, commandId) =>
    api
      .post('/admin/catalog/publication', {
        offer: {
          ID: commandId,
          OfferID: id,
          Reason: 'owner_approved_test_offer',
          ExpectedRevision: Number(expectedRevision),
        },
      })
      .then(refreshPublicConfig),
  createTariff: (data) =>
    api.post('/admin/tariffs', data).then(refreshPublicConfig),
  updateTariff: (id, data) =>
    api.put(`/admin/tariffs/${id}`, data).then(refreshPublicConfig),
  deleteTariff: (id, revision) =>
    api
      .delete(`/admin/tariffs/${id}`, {
        headers: revision ? { 'If-Match': revision } : {},
      })
      .then(refreshPublicConfig),
  getSquads: () => api.get('/admin/squads'),
}

export const adminSupportApi = {
  claim: (ticketId, release = false) =>
    api.post('/admin/support/claim', { ticket_id: ticketId, release }),
  getTickets: (status = 'open', options = {}) =>
    api.get('/admin/support/tickets', { params: { status, ...options } }),
  getMessages: (ticketId, before) =>
    api.get(
      `/admin/support/messages?ticket_id=${encodeURIComponent(ticketId)}${before ? '&before_id=' + before : ''}`,
    ),
  readMessages: (ticketId, throughId) =>
    api.post('/admin/support/read', {
      ticket_id: ticketId,
      through_id: throughId,
    }),
  sendReply: (data, isMultipart = false, requestID, onUploadProgress) => {
    if (isMultipart) {
      return api.post('/admin/support/reply', data, {
        timeout: 195000,
        onUploadProgress,
        headers: {
          'Content-Type': 'multipart/form-data',
          ...(requestID ? { 'Idempotency-Key': requestID } : {}),
        },
      })
    }
    return api.post('/admin/support/reply', data, {
      headers: requestID ? { 'Idempotency-Key': requestID } : {},
    })
  },
  closeTicket: (ticketId) =>
    api.post('/admin/support/close', { ticket_id: ticketId }),
  getTemplates: () => api.get('/admin/support/templates'),
  createTemplate: (data) => api.post('/admin/support/templates', data),
  deleteTemplate: (id, revision) =>
    api.delete(`/admin/support/templates?id=${id}`, {
      headers: revision ? { 'If-Match': revision } : {},
    }),
}

export const adminMarketingApi = {
  getMailings: () => api.get('/admin/mailings'),
  getPromos: (status = 'active') =>
    api.get(`/admin/promocodes?status=${status}`),
  createPromo: (data) => api.post('/admin/promocodes', data),
  updatePromoScope: (data) => api.put('/admin/promocodes', data),
  deletePromo: (code, revision) =>
    api.delete(`/admin/promocodes?code=${encodeURIComponent(code)}`, {
      headers: revision ? { 'If-Match': revision } : {},
    }),
  sendMailing: (data) => api.post('/admin/mailing', data),
}

export const adminSettingsApi = {
  getAudit: (before) =>
    api.get('/admin/audit', { params: before ? { before } : {} }),
  getStats: () => api.get('/admin/stats'),
  getSettings: () => api.get('/admin/settings'),
  saveSettings: (data) =>
    api.post('/admin/settings_save', data).then(refreshPublicConfig),
  getGuideImages: (signal) => api.get('/admin/guide-images', { signal }),
  deleteGuideImage: (id, revision) =>
    api.delete(`/admin/guide-images/${id}`, {
      headers: revision ? { 'If-Match': revision } : {},
    }),
  uploadGuideImage: (data, requestID, onUploadProgress, signal) =>
    api.post('/admin/guide-images', data, {
      timeout: 75000,
      signal,
      onUploadProgress,
      headers: {
        'Content-Type': 'multipart/form-data',
        'Idempotency-Key': requestID,
      },
    }),
  uploadLogo: (logoBase64, revision) =>
    api.post('/admin/logo', {
      logo_base64: logoBase64,
      expected_revision: revision,
    }),
  getTeam: () => api.get('/admin/team'),
  createTeamMember: (data) => api.post('/admin/team', data),
  deleteTeamMember: (id, revision) =>
    api.delete(`/admin/team?id=${id}`, {
      headers: revision ? { 'If-Match': revision } : {},
    }),
}

export const adminAutomationsApi = {
  getRules: () => api.get('/admin/automations'),
  createRule: (data) => api.post('/admin/automations', data),
  updateRule: (id, data) => api.put(`/admin/automations/${id}`, data),
  deleteRule: (id, revision) =>
    api.delete(`/admin/automations/${id}`, {
      headers: revision ? { 'If-Match': revision } : {},
    }),
}

export const adminBypassApi = {
  get: () => api.get('/admin/bypass'),
  publishPackage: (id, expectedRevision, commandId) =>
    api
      .post('/admin/catalog/publication', {
        bypass: {
          ID: commandId,
          PackageID: id,
          Reason: 'owner_approved_test_bypass',
          ExpectedRevision: Number(expectedRevision),
        },
      })
      .then(refreshPublicConfig),
  saveConfig: (data) =>
    api.post('/admin/bypass', data).then(refreshPublicConfig),
  savePackage: (id, data) => api.put(`/admin/bypass/packages/${id}`, data),
}
