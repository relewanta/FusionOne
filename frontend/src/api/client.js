import axios from 'axios'
import { normalizeApiError } from './errors.js'

// The transport can be used without Vue, a router or browser storage.
export function createApiClient({
  onUnauthorized = () => {},
  onConsentRequired = () => {},
  ...options
} = {}) {
  const client = axios.create({
    baseURL: '/api',
    timeout: 15000,
    withCredentials: true,
    ...options,
  })
  client.interceptors.response.use(
    (response) => response,
    (error) => {
      if (axios.isCancel(error)) return Promise.reject(error)
      if (typeof window !== 'undefined') {
        const event =
          !error.response && error.request
            ? 'fusion:network-error'
            : error.response
              ? 'fusion:network-recovered'
              : null
        if (event) window.dispatchEvent(new Event(event))
      }
      const failure = normalizeApiError(error)
      if (failure.status === 401) onUnauthorized(failure)
      if (failure.status === 403 && failure.code === 'agreements_required')
        onConsentRequired(failure)
      return Promise.reject(failure)
    },
  )
  return client
}
let unauthorized = () => {}
export function setUnauthorizedHandler(handler) {
  unauthorized = handler
}
let consentRequired = () => {}
export function setConsentRequiredHandler(handler) {
  consentRequired = handler
}
const api = createApiClient({
  onUnauthorized: (error) => unauthorized(error),
  onConsentRequired: (error) => consentRequired(error),
})
export default api
