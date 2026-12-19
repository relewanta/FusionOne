export function createUserRouteGuard(validateSession) {
  return async (to) => {
    if (!to.meta?.requiresUser) return true

    try {
      await validateSession()
      return true
    } catch (error) {
      if (error?.status === 401) {
        return { path: '/login', query: to.query }
      }

      // Let protected views show their existing retry/error states when the
      // server is temporarily unavailable. The API remains authoritative.
      return true
    }
  }
}
