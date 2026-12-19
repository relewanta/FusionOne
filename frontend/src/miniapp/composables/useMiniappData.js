import { ref, computed } from 'vue'
import { userApi, webApi } from '@/api'
import { syncNotificationTimezone } from '@/app/notificationTimezone'
import { recordNotificationAttribution } from '@/app/notificationAttribution'

// Общее хранилище данных Mini App. Профиль и конфиг лежат на уровне модуля,
// поэтому при переключении вкладок экран рисуется сразу из кэша,
// а свежие данные подтягиваются в фоне.
const profile = ref(null)
const config = ref(null)
const loaded = ref(false)
const error = ref('')
let inflight = null
let generation = 0

const accepting = ref(false)
const consentError = ref('')
async function acceptTerms() {
 if (accepting.value) return
 const version=generation
 accepting.value = true; consentError.value = ''
 try {
  await userApi.acceptAgreements(config.value?.legal_version, 'miniapp')
  if(version!==generation)return
  const response=await userApi.getMe()
  if(version===generation)profile.value=response.data
 }
 catch (e) {
  if(version!==generation)return
  consentError.value = e.message || 'Не удалось подтвердить условия. Повторите попытку.'
  if(e.status===409)await refreshConsent()
 }
 finally { if(version===generation)accepting.value = false }
}

// A server consent denial invalidates both local state and the shared public
// config cache. Older loads/acceptance responses cannot restore stale consent.
function refreshConsent() {
 generation++
 inflight=null
 accepting.value=false
 if(profile.value?.user)profile.value={...profile.value,user:{...profile.value.user,agreements_accepted:false}}
 config.value=null
 webApi.invalidateConfig()
 return load()
}

const load = () => {
  if (inflight) return inflight
  const version = generation
  inflight = (async () => {
    try {
      const [me, cfg] = await Promise.allSettled([userApi.getMe(), webApi.getConfig()])
      if(version!==generation)return
      if (me.status !== 'fulfilled') throw me.reason
      profile.value = me.value.data
      recordNotificationAttribution(profile.value?.user?.id)
      if(profile.value?.user?.agreements_accepted)syncNotificationTimezone(profile.value.user.id)
      if (cfg.status === 'fulfilled') { config.value = cfg.value.data; document.title = cfg.value.data.app_name || 'VPN' }
      else if (!config.value) error.value = 'Настройки подключения временно недоступны. Попробуйте обновить данные.'
      loaded.value = true
      if (cfg.status === 'fulfilled') error.value = ''
    } catch (e) {
      if(version!==generation)return
      error.value = e.message || 'Не удалось загрузить данные'
    } finally {
      if(version===generation)inflight = null
    }
  })()
  return inflight
}

export function useMiniappData() {
  const user = computed(() => profile.value?.user || {})
  const hasActiveVPN = computed(() => Boolean(profile.value?.has_active_vpn))
  // Presentation of the canonical server status never enables VPN credentials.
  const accessPending = computed(() => !hasActiveVPN.value && profile.value?.status_text === 'Ожидает применения')
  const hasBought = computed(() => Boolean(profile.value?.has_bought))
  const daysLeft = computed(() => Math.max(0, Number(profile.value?.days_left || 0)))
  const activeDiscount = computed(() => Number(user.value.active_discount || 0))

  const tariffs = computed(() =>
    [...(config.value?.tariffs || [])].sort(
      (a, b) => Number(a.sort_order || 0) - Number(b.sort_order || 0) || Number(a.duration_days) - Number(b.duration_days)
    )
  )
  const vpnApps = computed(() => config.value?.vpn_apps || [])

  return {
    profile, config, loaded, error,
    user, hasActiveVPN, accessPending, hasBought, daysLeft, activeDiscount, tariffs, vpnApps,
    load, refreshConsent, accepting, consentError, acceptTerms,
  }
}

export function resetMiniappData(){generation++;inflight=null;accepting.value=false;consentError.value='';profile.value=null;config.value=null;loaded.value=false;error.value=''}
