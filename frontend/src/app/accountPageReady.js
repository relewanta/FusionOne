import { computed, ref, watch } from 'vue'

export const accountPageReadyKey = Symbol('account-page-ready')

export function createMiniappStartup({
  isLoading,
  isAuthenticated,
  loaded,
  error,
  config,
  profile,
  closedTestReadOnly,
  showTrialPreparation,
  closedTestRestrictedRoute,
  route,
}) {
  const dashboardReady = ref(false)
  const startupFinished = ref(false)
  const startupPending = computed(() => {
    if (isLoading.value) return true
    if (!isAuthenticated.value) return false
    if (!loaded.value) return !error.value
    if (!config.value) return false
    if (!profile.value?.user?.agreements_accepted && !closedTestReadOnly.value)
      return false
    if (
      showTrialPreparation.value ||
      (closedTestReadOnly.value && closedTestRestrictedRoute.value)
    )
      return false
    return route.name === 'MiniDashboard' && !dashboardReady.value
  })
  watch(
    startupPending,
    (pending) => {
      if (!pending) startupFinished.value = true
    },
    { immediate: true },
  )
  const loading = computed(
    () => isLoading.value || (!startupFinished.value && startupPending.value),
  )
  function reset() {
    startupFinished.value = false
    dashboardReady.value = false
  }
  function pageReady() {
    dashboardReady.value = true
  }
  return { loading, reset, pageReady }
}
