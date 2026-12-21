import { ref } from 'vue'

const protectedInitialPath = (() => {
  if (typeof window === 'undefined') return false
  if (
    /^\/(?:dashboard|onboarding|orders(?:\/|$))/.test(window.location.pathname)
  )
    return true
  try {
    return (
      window.location.pathname === '/login' &&
      window.localStorage.getItem('user_logged_in') === 'true'
    )
  } catch {
    return false
  }
})()

export const accountEntryPending = ref(protectedInitialPath)

export function requiredAccountStep(profile, config) {
  const user = profile?.user
  if (!user?.agreements_accepted) return '/onboarding'
  if (config?.r1_checkout === false && !user.onboarding_completed)
    return '/onboarding'
  return null
}

export async function completeLegacyOnboarding(complete, getProfile) {
  await complete()
  const profile = (await getProfile()).data
  if (!profile?.user?.onboarding_completed)
    throw new Error(
      'Не удалось подтвердить завершение онбординга. Повторите запрос.',
    )
  return profile
}
