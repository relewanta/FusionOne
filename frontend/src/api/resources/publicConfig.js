// Only the public endpoint's JSON enters this resource. Profiles, sessions,
// consent/nonces and transport credentials never enter shared state.
export function createPublicConfigResource(
  fetchConfig,
  { now = Date.now, ttlMs = 10000 } = {},
) {
  let cached = null
  let expires = 0
  let pending = null
  let version = 0
  const copy = (data) => JSON.parse(JSON.stringify(data))
  function invalidate() {
    version++
    cached = null
    expires = 0
    pending = null
  }
  function load({ signal, force = false, ...options } = {}) {
    if (signal?.aborted)
      return Promise.reject(new DOMException('Aborted', 'AbortError'))
    let request
    if (!force && cached && now() < expires) request = Promise.resolve(cached)
    else {
      if (!pending) {
        const current = version
        const active = Promise.resolve()
          .then(() => fetchConfig(options))
          .then(({ data }) => {
            const value = copy(data)
            if (current === version) {
              cached = value
              expires = now() + ttlMs
            }
            return value
          })
          .finally(() => {
            if (pending === active) pending = null
          })
        pending = active
      }
      request = pending
    }
    // Consumer cancellation never cancels the shared public request.
    return new Promise((resolve, reject) => {
      const aborted = () => reject(new DOMException('Aborted', 'AbortError'))
      signal?.addEventListener('abort', aborted, { once: true })
      request
        .then((data) => resolve({ data: copy(data) }), reject)
        .finally(() => signal?.removeEventListener('abort', aborted))
    })
  }
  return { load, invalidate }
}
