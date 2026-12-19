import { onMounted, onUnmounted, watch } from 'vue'
export function useTrialRefresh(pending, refresh) {
  let timer, alive = true, busy = false, attempts = 0
  function clear() { clearTimeout(timer); timer = undefined }
  function schedule() {
    clear()
    if (alive && pending() && !document.hidden)
      timer = setTimeout(check, attempts < 10 ? 1000 : 5000)
  }
  async function check() {
    clear()
    if (!alive || busy || document.hidden || !pending()) return
    busy = true
    try { await refresh() }
    catch { /* The owning resource displays errors and retains the last state. */ }
    finally { busy = false; attempts++; schedule() }
  }
  watch(pending, () => { attempts = 0; schedule() }, { immediate: true })
  function visibility() { clear(); if (!document.hidden) check() }
  onMounted(() => document.addEventListener('visibilitychange', visibility))
  onUnmounted(() => { alive = false; clear(); document.removeEventListener('visibilitychange', visibility) })
}
