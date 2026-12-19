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
