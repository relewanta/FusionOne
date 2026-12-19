import { ref } from 'vue'

/**
 * Account data belongs to this screen instance, never to a module singleton.
 * Each reload cancels its predecessor and only the newest result can commit.
 * Partial failures preserve previous sections; an identity change clears them.
 */
export function createAccountResource({ getProfile, getDevices, getConfig }) {
  const profile = ref(null)
  const devices = ref([])
  const config = ref({})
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
      const changedOwner = profile.value?.user?.id !== me.value.data?.user?.id
      profile.value = me.value.data
      if (changedOwner) {
        devices.value = []
        config.value = {}
      }
      if (dev.status === 'fulfilled')
        devices.value = dev.value.data.devices || []
      if (cfg.status === 'fulfilled') config.value = cfg.value.data
      partialErrors.value = [dev, cfg]
        .filter((result) => result.status === 'rejected')
        .map((result) => result.reason)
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
    config,
    loading,
    error,
    partialErrors,
    load,
    dispose,
  }
}
