const uuid = (value) =>
  typeof value === 'string' &&
  /^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/.test(value) &&
  value !== '00000000-0000-0000-0000-000000000000'
export const resumeOrder = (value) => (uuid(value) ? value : '')
export const orderRoute = (value) => (uuid(value) ? `/orders/${value}` : null)
export const authDestination = (value) => orderRoute(value) || '/dashboard'
export const orderFromPath = (path) =>
  resumeOrder(/^\/orders\/([^/]+)\/?$/.exec(path)?.[1])
export const orderAuthURL = (value) =>
  uuid(value) ? `/login?order=${value}` : '/login'
export const orderConsentURL = (value) =>
  uuid(value) ? `/onboarding?order=${value}` : '/onboarding'
export const miniOrderURL = (value) =>
  uuid(value) ? `/app/billing?order=${value}` : '/app/billing'

// Reserve a browser tab during the click, before the server creates or checks
// the invoice. Telegram uses its platform link handler instead.
export function holdPaymentTab(channel) {
  if (channel === 'miniapp' && window.Telegram?.WebApp?.openLink) return null
  const tab = window.open('about:blank', '_blank')
  if (tab) tab.opener = null
  return tab
}

export function showPaymentPage(channel, url, tab) {
  if (!url) {
    tab?.close()
    return
  }
  if (channel === 'miniapp' && window.Telegram?.WebApp?.openLink)
    window.Telegram.WebApp.openLink(url)
  else if (tab) {
    if (!tab.closed) tab.location.replace(url)
  } else window.location.assign(url)
}
