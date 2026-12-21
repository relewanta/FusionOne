export function createUserRouteGuard(
  validateSession,
  {
    getConfig = async () => null,
    requiredStep = () => null,
    hasLoginHint = () => false,
    authDestination = () => '/dashboard',
    routeQuery = (to) => to.query,
    setPending = () => {},
  } = {},
) {
  return async (to) => {
    const loginRecovery = to.name === 'Login' && hasLoginHint()
    const requiresUser =
      to.meta?.requiresUser || to.name === 'Order' || loginRecovery
    if (!requiresUser) return true

    const accountEntry =
      to.name === 'Dashboard' || to.name === 'Order' || loginRecovery
    const query = routeQuery(to)
    if (accountEntry || to.meta?.requiresUser) setPending()

    try {
      const profile = await validateSession()
      if (accountEntry) {
        const consentStep = requiredStep(profile, null)
        if (consentStep) return { path: consentStep, query }

        try {
          const config = await getConfig()
          const step = requiredStep(profile, config?.data ?? config)
          if (step) return { path: step, query }
        } catch (error) {
          if (error?.status === 401) throw error
          if (loginRecovery) return { path: authDestination(to), query }
        }
      }

      if (loginRecovery) return { path: authDestination(to), query }
      return true
    } catch (error) {
      if (error?.status === 401) {
        if (loginRecovery) return true
        return { path: '/login', query }
      }

      // Let protected views show their existing retry/error states when the
      // server is temporarily unavailable. The API remains authoritative.
      if (loginRecovery) return { path: authDestination(to), query }
      return true
    }
  }
}
