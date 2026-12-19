import { ref } from 'vue'

// Account-scoped data survives tab changes. Refresh retains the last balance;
// changing identity or disposing the owner cancels stale responses.
export function createBypassResource(getData) {
  const view = ref(null),
    error = ref(''),
    loading = ref(false),
    initialized = ref(false)
  let owner = '',
    generation = 0,
    request = null,
    controller,
    updated = 0,
    disposed = false
  function reset(nextOwner = '') {
    generation++
    controller?.abort()
    request = null
    owner = nextOwner
    view.value = null
    error.value = ''
    loading.value = false
    initialized.value = false
    updated = 0
  }
  function load(nextOwner = owner, { force = false } = {}) {
    if (disposed) return Promise.resolve()
    if (nextOwner !== owner) reset(nextOwner)
    if (!owner) return Promise.resolve()
    if (request) return request
    if (!force && view.value && Date.now() - updated < 30000)
      return Promise.resolve()
    const epoch = generation
    controller = new AbortController()
    loading.value = true
    request = (async () => {
      try {
        const { data } = await getData({ signal: controller.signal })
        if (disposed || epoch !== generation) return
        if (
          !data ||
          typeof data.enabled !== 'boolean' ||
          !['purchased_bytes', 'used_bytes', 'remaining_bytes'].every(
            (key) => Number.isFinite(data[key]) && data[key] >= 0,
          ) ||
          !Array.isArray(data.packages)
        )
          throw Error('Не удалось загрузить трафик')
        view.value = data
        error.value = ''
        updated = Date.now()
      } catch (failure) {
        if (!disposed && epoch === generation)
          error.value = failure.message || 'Не удалось загрузить трафик'
      } finally {
        if (!disposed && epoch === generation) {
          loading.value = false
          initialized.value = true
          request = null
        }
      }
    })()
    return request
  }
  function dispose() {
    reset()
    disposed = true
  }
  return { view, error, loading, initialized, load, reset, dispose }
}
