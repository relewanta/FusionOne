import { nextTick, onScopeDispose, watch } from 'vue'
import { navigation } from '../model/content'

// Fragment navigation happens before the asynchronous Vue route exists. Wait
// for content, fonts and pin measurements before honoring the initial fragment.
// A visitor's own interaction always wins over this one-time positioning.
export function useLandingAnchors(root, motionReady, contentStatus) {
  const initialHash = window.location.hash
  if (!navigation.some((item) => item.href === initialHash)) return
  let handled = false
  let frame = 0
  const events = ['wheel', 'touchstart', 'pointerdown', 'keydown']
  function detach() {
    events.forEach((event) => window.removeEventListener(event, cancel))
  }
  function cancel() {
    handled = true
    cancelAnimationFrame(frame)
    detach()
  }
  events.forEach((event) =>
    window.addEventListener(event, cancel, { passive: true, once: true }),
  )
  watch(
    [motionReady, contentStatus],
    async ([ready, status]) => {
      if (handled || !ready || status === 'loading') return
      await nextTick()
      if (handled) return
      frame = requestAnimationFrame(() => {
        if (handled || window.location.hash !== initialHash) return
        const section = document.getElementById(initialHash.slice(1))
        if (!root.value?.contains(section)) return
        section.scrollIntoView({ block: 'start', behavior: 'instant' })
        const heading = section.querySelector('h2')
        if (heading) {
          heading.setAttribute('tabindex', '-1')
          heading.focus({ preventScroll: true })
        }
        handled = true
        detach()
      })
    },
    { immediate: true, flush: 'post' },
  )
  onScopeDispose(cancel)
}
