import { watch, onScopeDispose } from 'vue'
// Content changes immediately; the incoming surface settles without delaying navigation.
export function useContentMotion(element, source) {
  let animation
  const media = matchMedia('(prefers-reduced-motion: reduce)')
  const cancel = () => {
    animation?.cancel()
    animation = null
  }
  const stop = watch(
    source,
    () => {
      cancel()
      if (!media.matches && element.value?.animate) {
        animation = element.value.animate(
          [
            { opacity: 0.45, transform: 'translateY(4px)' },
            { opacity: 1, transform: 'translateY(0)' },
          ],
          { duration: 220, easing: 'cubic-bezier(.22,1,.36,1)' },
        )
        animation.finished.catch(() => {})
      }
    },
    { flush: 'post' },
  )
  media.addEventListener('change', cancel)
  onScopeDispose(() => {
    stop()
    cancel()
    media.removeEventListener('change', cancel)
  })
}
