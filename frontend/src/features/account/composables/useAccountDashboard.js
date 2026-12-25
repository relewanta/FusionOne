import { ref, computed, inject, onMounted, onUnmounted } from 'vue'
import { accountPageReadyKey } from '@/app/accountPageReady'
import { useTrialPreparation } from '@/composables/useTrialPreparation'
import { useTrialRefresh } from '@/composables/useTrialRefresh'
import { orderTariffsByAdmin } from '@/features/billing/model/tariffOrder'
import { userApi, webApi } from '@/api'
import { useBranding } from '@/composables/useBranding'
import { useToast } from '@/composables/useToast'
import { useUserAuth } from '@/composables/useUserAuth'
import { useSiteUrls } from '@/composables/useSiteUrls'
import { createAccountResource } from './createAccountResource'
import { provideBypassData } from '@/composables/useBypassData'
import { useAccountNavigation } from './useAccountNavigation'
import { useAccountActions } from './useAccountActions'
import { useAccountSupport } from './useAccountSupport'
import { syncNotificationTimezone } from '@/app/notificationTimezone'
import { recordNotificationAttribution } from '@/app/notificationAttribution'
import { finishAccountEntry } from '@/app/accountEntry'
import {
  forgetSubscriptionIntent,
  subscriptionTracking,
} from '@/features/billing/model/subscriptionCheckout'

export function useAccountDashboard() {
  const notifyPageReady = inject(accountPageReadyKey, () => {})
  const branding = useBranding()
  const { showToast } = useToast(),
    { logout } = useUserAuth(),
    { landingUrl } = useSiteUrls()
  const navigation = useAccountNavigation(branding)
  const { router, route } = navigation
  const resource = createAccountResource({
    getProfile: userApi.getMe,
    getDevices: userApi.getDevices,
    getConfig: webApi.getConfig,
  })
  const {
    profile,
    devices,
    devicesCount,
    devicesLoaded,
    devicesError,
    config,
    configError,
    loading,
  } = resource
  const bypass = provideBypassData(
    computed(() => profile.value?.user?.id || ''),
  )
  const { preparing: trialPreparing, status: trialPreparationStatus } =
    useTrialPreparation(profile, () => true, bypass)
  useTrialRefresh(
    () => Boolean(profile.value?.trial_pending),
    () => loadData(),
  )
  const loadError = computed(() => Boolean(resource.error.value))
  const activeTariffs = computed(() =>
    orderTariffsByAdmin(config.value?.tariffs),
  )
  const vpnApps = computed(() => config.value?.vpn_apps || [])
  // A landing offer only seeds the selection. loadData below validates it
  // against the current public catalog before checkout can display it.
  const selectedTariffId = ref(
    typeof route.query.tariff === 'string' ? route.query.tariff : null,
  )
  const selectedTariff = computed(() =>
    activeTariffs.value.find((t) => t.id === selectedTariffId.value),
  )
  const currentTariff = computed(
    () =>
      activeTariffs.value.find(
        (t) => t.id === profile.value?.user?.tariff_id,
      ) || null,
  )
  const canDecreaseDeviceLimit = computed(() =>
    Boolean(
      currentTariff.value &&
      profile.value?.user?.devices_count > currentTariff.value.included_devices,
    ),
  )
  let pendingLoad = null
  function loadData() {
    if (pendingLoad) return pendingLoad
    pendingLoad = runLoad().finally(() => {
      pendingLoad = null
    })
    return pendingLoad
  }
  async function runLoad() {
    try {
      if (!(await resource.load())) {
        if (resource.error.value && resource.error.value.status !== 401)
          showToast(resource.error.value.message, true)
        return
      }
      await bypass.load(profile.value.user.id)
      recordNotificationAttribution(profile.value.user.id)
      syncNotificationTimezone(profile.value.user.id)
      if (resource.partialErrors.value.length)
        showToast(
          'Некоторые данные кабинета временно недоступны. Подробности и повторная загрузка доступны в соответствующем разделе.',
          true,
        )
      if (
        !activeTariffs.value.some((t) => t.id === selectedTariffId.value) &&
        activeTariffs.value.length
      )
        selectedTariffId.value =
          currentTariff.value?.id || activeTariffs.value[0].id
    } finally {
      finishAccountEntry()
      notifyPageReady()
    }
  }
  const actions = useAccountActions({
    profile,
    currentTariff,
    selectedTariffId,
    selectedTariff,
    loading,
    loadError,
    loadData,
    showToast,
    logout,
    router,
    landingUrl,
  })
  const support = useAccountSupport(profile)
  function purchaseFulfilled() {
    window.dispatchEvent(new Event('fusion:purchase-fulfilled'))
  }
  function renewSubscription() {
    const owner = profile.value?.user?.id
    forgetSubscriptionIntent(owner)
    subscriptionTracking(owner, '')
    navigation.renewSubscription()
  }
  onMounted(() =>
    window.addEventListener('fusion:purchase-fulfilled', loadData),
  )
  onUnmounted(() =>
    window.removeEventListener('fusion:purchase-fulfilled', loadData),
  )
  onMounted(loadData)
  onUnmounted(resource.dispose)
  const isSoon = computed(
    () =>
      profile.value?.has_active_vpn &&
      profile.value?.days_left <= 3 &&
      profile.value?.has_bought,
  )
  const statusLabel = computed(() =>
    profile.value?.has_active_vpn
      ? isSoon.value
        ? 'Скоро закончится'
        : profile.value.has_bought
          ? 'Активна'
          : 'Пробный период'
      : profile.value?.user?.expire_at
        ? 'Подписка закончилась'
        : 'Нет подписки',
  )
  const statusTone = computed(() =>
    profile.value?.has_active_vpn
      ? isSoon.value
        ? 'ac-warning'
        : profile.value.has_bought
          ? 'ac-success'
          : 'ac-accent'
      : 'ac-muted',
  )

  return {
    r1Checkout: computed(() => config.value?.r1_checkout === true),
    legalConfig: computed(() => ({
      legal_version: config.value?.legal_version || '',
      legal_published_at: config.value?.legal_published_at || '',
      terms_url: config.value?.terms_url || '',
      rules_url: config.value?.rules_url || '',
      privacy_url: config.value?.privacy_url || '',
    })),
    branding,
    accountFaqText: computed(() => config.value?.account_faq_text || ''),
    accountFaqEnabled: computed(
      () => config.value?.account_faq_enabled === true,
    ),
    profile,
    devices,
    devicesCount,
    devicesLoaded,
    devicesError,
    configError,
    activeTariffs,
    vpnApps,
    loading,
    loadError,
    loadData,
    trialPreparing,
    trialPreparationStatus,
    selectedTariffId,
    currentTariff,
    canDecreaseDeviceLimit,
    statusTone,
    statusLabel,
    purchaseFulfilled,
    ...navigation,
    renewSubscription,
    ...actions,
    ...support,
  }
}
