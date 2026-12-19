import api from '../client.js'

export const adminAuthApi = {
  me: () => api.get('/admin/me'),
  login: (credentials) => api.post('/admin/login', credentials),
  logout: () => api.post('/admin/logout'),
}

export const userAuthApi = {
  sendCode: (email) => api.post('/auth/send-code', { email }),
  verifyCode: (email, code) => api.post('/auth/verify', { email, code }),
  logout: () => api.post('/auth/logout'),
}
