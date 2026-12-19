/** Pointer feedback is installed once and disposed during hot reload. */
export function installPressFeedback() {
  const cleanups = []
  const listen = (event, handler, options) => {
    document.addEventListener(event, handler, options)
    cleanups.push(() => document.removeEventListener(event, handler, options))
  }
  // Confirm a tap before animating: touching a control can also begin a scroll.
  const reducedMotion = matchMedia('(prefers-reduced-motion: reduce)')
  const controlAt = (target) =>
    target.closest?.(
      '.miniapp-root button:not(:disabled),.miniapp-root a,.liquid-sheet button:not(:disabled)',
    )
  let press = null
  function pressFeedback(button) {
    if (reducedMotion.matches || !button?.isConnected) return
    button.querySelector('.m-press-highlight')?.remove()
    const glow = document.createElement('span')
    glow.className = 'm-press-highlight'
    glow.setAttribute('aria-hidden', 'true')
    button.append(glow)
    const animation = glow.animate(
      [{ opacity: 0 }, { opacity: 1, offset: 0.35 }, { opacity: 0 }],
      { duration: 230 },
    )
    animation.finished.catch(() => {}).finally(() => glow.remove())
    if (matchMedia('(pointer: coarse)').matches) {
      button
        .animate(
          [
            { transform: 'scale(1)' },
            { transform: 'scale(.985)' },
            { transform: 'scale(1)' },
          ],
          { duration: 180, easing: 'ease-out' },
        )
        .finished.catch(() => {})
    }
  }
  listen(
    'pointerdown',
    (event) => {
      press = null
      if (event.button !== 0 || !event.isPrimary || reducedMotion.matches)
        return
      const button = controlAt(event.target)
      if (button)
        press = {
          button,
          id: event.pointerId,
          x: event.clientX,
          y: event.clientY,
          time: event.timeStamp,
        }
    },
    { passive: true },
  )
  listen(
    'pointermove',
    (event) => {
      if (
        press?.id === event.pointerId &&
        Math.hypot(event.clientX - press.x, event.clientY - press.y) > 10
      )
        press = null
    },
    { passive: true },
  )
  listen(
    'pointercancel',
    () => {
      press = null
    },
    { passive: true },
  )
  listen(
    'pointerup',
    (event) => {
      const tap = press
      press = null
      if (
        !tap ||
        tap.id !== event.pointerId ||
        event.timeStamp - tap.time > 600
      )
        return
      if (
        Math.hypot(event.clientX - tap.x, event.clientY - tap.y) > 10 ||
        controlAt(event.target) !== tap.button
      )
        return
      pressFeedback(tap.button)
    },
    { passive: true },
  )
  listen('keydown', (event) => {
    if (
      !event.repeat &&
      !event.isComposing &&
      ['Enter', ' '].includes(event.key)
    )
      pressFeedback(controlAt(event.target))
  })

  return () => {
    press = null
    for (const cleanup of cleanups) cleanup()
  }
}
