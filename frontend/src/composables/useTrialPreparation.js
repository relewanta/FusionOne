import { computed, ref, watch } from 'vue'
import { provideBypassData } from './useBypassData'

// Do not cache a pre-activation zero balance. The same resource is handed to
// the account after activation and its first authoritative balance have loaded.
export function useTrialPreparation(
  profile,
  legacyTraffic = () => true,
  sharedTraffic = null,
) {
  const pending = computed(() =>
    Boolean(profile.value?.trial_pending && !profile.value?.has_bought),
  )
  const seenPending = ref(false)
  const traffic =
    sharedTraffic ||
    provideBypassData(() =>
      legacyTraffic() &&
      profile.value?.user?.agreements_accepted &&
      !pending.value
        ? profile.value.user.id
        : '',
    )
  watch(
    () => [profile.value?.user?.id, pending.value],
    ([id, active], previous) => {
      if (id !== previous?.[0]) seenPending.value = false
      if (active) seenPending.value = true
    },
    { immediate: true, flush: 'sync' },
  )
  watch(
    () => !pending.value && traffic.initialized.value,
    (ready) => {
      if (ready) seenPending.value = false
    },
    { flush: 'sync' },
  )
  const preparing = computed(
    () =>
      pending.value ||
      (legacyTraffic() && seenPending.value && !traffic.initialized.value),
  )
  const status = computed(() =>
    pending.value ? profile.value.trial_status || 'pending' : 'finishing',
  )
  return { preparing, status }
}
