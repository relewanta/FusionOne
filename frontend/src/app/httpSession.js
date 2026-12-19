import {
  orderFromPath,
  orderAuthURL,
  orderConsentURL,
} from '../features/billing/model/orderReturn.js'
import {
  setUnauthorizedHandler,
  setConsentRequiredHandler,
} from '../api/client.js'
import { clearAdminSession } from '../composables/adminSession.js'

/** Register browser navigation policy once at the application entry point. */
export function installHttpSessionHandling() {
  setConsentRequiredHandler(() => {
    const path = window.location.pathname
    if (path === '/app' || path.startsWith('/app/'))
      window.dispatchEvent(new CustomEvent('fusion:consent-required'))
    else if (orderFromPath(path))
      window.location.replace(orderConsentURL(orderFromPath(path)))
    else if (path === '/dashboard')
      window.location.replace('/onboarding' + window.location.search)
  })
  setUnauthorizedHandler(() => {
    const path = window.location.pathname
    if (path === '/app' || path.startsWith('/app/')) {
      window.dispatchEvent(new CustomEvent('fusion:session-expired'))
    } else if (orderFromPath(path)) {
      localStorage.removeItem('user_logged_in')
      window.location.replace(orderAuthURL(orderFromPath(path)))
    } else if (path.includes('admin')) {
      clearAdminSession()
      if (!path.endsWith('/admin')) window.location.href = '/admin'
    } else if (path.includes('dashboard') || path.includes('onboarding')) {
      localStorage.removeItem('user_logged_in')
      window.location.href = '/login'
    }
  })
}
