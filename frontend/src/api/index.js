// Public API module; endpoint implementations are grouped by domain.
export { default } from './client.js'
export { webApi } from './endpoints/public.js'
export { adminAuthApi, userAuthApi } from './endpoints/auth.js'
export {
  adminUsersApi,
  adminTariffsApi,
  adminSupportApi,
  adminMarketingApi,
  adminSettingsApi,
  adminAutomationsApi,
  adminBypassApi,
  adminNotificationsApi,
} from './endpoints/admin.js'
export { userApi } from './endpoints/account.js'
