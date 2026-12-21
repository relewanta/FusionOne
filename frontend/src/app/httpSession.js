import {
  orderFromPath,
  orderAuthURL,
  orderConsentURL,
} from '../features/billing/model/orderReturn.js'
import {
  setUnauthorizedHandler,
  setConsentRequiredHandler,
} from '../api/client.js'
import { accountEntryPending } from './accountEntry.js'
import { clearAdminSession } from '../composables/adminSession.js'

/** Register browser navigation policy once at the application entry point. */
export function installHttpSessionHandling(router) {
  const navigate = (destination) => {
    if (router) void router.replace(destination)
    else window.location.replace(destination)
  }
  setConsentRequiredHandler(() => {
    const path = window.location.pathname
    if (path === '/app' || path.startsWith('/app/'))
      window.dispatchEvent(new CustomEvent('fusion:consent-required'))
    else if (orderFromPath(path)) {
      accountEntryPending.value = true
      navigate(orderConsentURL(orderFromPath(path)))
    } else if (path === '/dashboard') {
      accountEntryPending.value = true
      navigate('/onboarding' + window.location.search)
    }
  })
  setUnauthorizedHandler(() => {
    const path = window.location.pathname
    if (path === '/app' || path.startsWith('/app/')) {
      window.dispatchEvent(new CustomEvent('fusion:session-expired'))
    } else if (orderFromPath(path)) {
      localStorage.removeItem('user_logged_in')
      accountEntryPending.value = true
      navigate(orderAuthURL(orderFromPath(path)))
    } else if (path.includes('admin')) {
      clearAdminSession()
      if (!path.endsWith('/admin')) window.location.href = '/admin'
    } else if (path.includes('dashboard') || path.includes('onboarding')) {
      localStorage.removeItem('user_logged_in')
      accountEntryPending.value = true
      navigate('/login' + window.location.search)
    } else if (router) {
      localStorage.removeItem('user_logged_in')
      accountEntryPending.value = true
      navigate('/login' + window.location.search)
    }
  })
}
