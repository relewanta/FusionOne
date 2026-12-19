import { ref } from 'vue'

/**
 * Account data belongs to this screen instance, never to a module singleton.
 * Each reload cancels its predecessor and only the newest result can commit.
 * Partial failures preserve previous sections; an identity change clears them.
 */
export function createAccountResource({ getProfile, getDevices, getConfig }) {
  const profile = ref(null)
  const devices = ref([])
  const devicesCount = ref(null)
  const devicesLoaded = ref(false)
  const devicesError = ref(null)
  const config = ref({})
  const configLoaded = ref(false)
  const configError = ref(null)
  const loading = ref(true)
  const error = ref(null)
  const partialErrors = ref([])
  let version = 0
  let controller = null
  let disposed = false

  async function load() {
    if (disposed) return false
    const current = ++version
    controller?.abort()
    controller = new AbortController()
    const options = { signal: controller.signal }
    loading.value = true
    error.value = null
    try {
      const [me, dev, cfg] = await Promise.allSettled([
        getProfile(options),
        getDevices(options),
        getConfig(options),
      ])
      if (disposed || current !== version) return false
      if (me.status !== 'fulfilled') throw me.reason
      if (!me.value?.data?.user?.id)
        throw new Error('Не удалось загрузить профиль пользователя')
      const changedOwner = profile.value?.user?.id !== me.value.data?.user?.id
      profile.value = me.value.data
      if (changedOwner) {
        devices.value = []
        devicesCount.value = null
        devicesLoaded.value = false
        devicesError.value = null
        config.value = {}
        configLoaded.value = false
        configError.value = null
      }
      const deviceData = dev.value?.data
      const validDeviceCount =
        !Object.hasOwn(deviceData || {}, 'used') ||
        (Number.isSafeInteger(deviceData.used) && deviceData.used >= 0)
      if (
        dev.status === 'fulfilled' &&
        Array.isArray(deviceData?.devices) &&
        validDeviceCount
      ) {
        devices.value = deviceData.devices
        devicesCount.value = Number.isSafeInteger(deviceData.used)
          ? deviceData.used
          : deviceData.devices.length
        devicesLoaded.value = true
        devicesError.value = null
      } else {
        devicesError.value =
          dev.status === 'rejected'
            ? dev.reason
            : new Error('Сервер вернул неверный список устройств')
      }
      if (
        cfg.status === 'fulfilled' &&
        cfg.value?.data &&
        typeof cfg.value.data === 'object' &&
        !Array.isArray(cfg.value.data)
      ) {
        config.value = cfg.value.data
        configLoaded.value = true
        configError.value = null
      } else {
        configError.value =
          cfg.status === 'rejected'
            ? cfg.reason
            : new Error('Сервер вернул неверные настройки кабинета')
      }
      partialErrors.value = [devicesError.value, configError.value].filter(
        Boolean,
      )
      return true
    } catch (failure) {
      if (!disposed && current === version) error.value = failure
      return false
    } finally {
      if (!disposed && current === version) loading.value = false
    }
  }
  function dispose() {
    disposed = true
    version++
    controller?.abort()
  }
  return {
    profile,
    devices,
    devicesCount,
    devicesLoaded,
    devicesError,
    config,
    configLoaded,
    configError,
    loading,
    error,
    partialErrors,
    load,
    dispose,
  }
}
