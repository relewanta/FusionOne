import { ref, computed, watch, onScopeDispose } from 'vue'
import { imageGeometry, boundImage, zoomImage } from '@/utils/imageZoom.js'

// Shared gestures for photos and videos; only transform the media, never layout.
export function useMediaZoom(
  frame,
  { dimensions, enabled, fitWidthOnZoom = true, maxScale = 64 },
) {
  const position = ref({ scale: 1, x: 0, y: 0 })
  const geometry = ref(imageGeometry(0, 0, 0, 0)),
    dragging = ref(false)
  let observer,
    mouse = null,
    gesture = null,
    tap = null
  const mediaStyle = computed(() => ({
    width: geometry.value.baseWidth + 'px',
    height: geometry.value.baseHeight + 'px',
    opacity: enabled() ? 1 : 0,
    transform: `translate(-50%, -50%) translate3d(${position.value.x}px, ${position.value.y}px, 0) scale(${position.value.scale})`,
  }))
  function measure() {
    if (!frame.value) return
    const [width, height] = dimensions()
    const next = imageGeometry(
      frame.value.clientWidth,
      frame.value.clientHeight,
      width,
      height,
    )
    geometry.value = { ...next, maxScale: Math.min(maxScale, next.maxScale) }
    position.value = boundImage(position.value, geometry.value)
  }
  function reset() {
    position.value = { scale: 1, x: 0, y: 0 }
  }
  function cancelGestures() {
    mouse = gesture = tap = null
    dragging.value = false
  }
  function local(x, y) {
    const rect = frame.value.getBoundingClientRect()
    return {
      x: x - rect.left - rect.width / 2,
      y: y - rect.top - rect.height / 2,
    }
  }
  function change(scale, anchor = { x: 0, y: 0 }) {
    if (enabled())
      position.value = zoomImage(position.value, scale, anchor, geometry.value)
  }
  function enlarge(anchor) {
    const g = geometry.value
    if (fitWidthOnZoom && g.fitWidth > 2.4) {
      change(g.fitWidth)
      // A long screenshot opens at its first line, rather than in the middle.
      position.value = boundImage(
        {
          ...position.value,
          y: (g.baseHeight * position.value.scale - g.height) / 2,
        },
        g,
      )
    } else change(2, anchor)
  }
  function toggle(anchor) {
    if (position.value.scale > 1) reset()
    else enlarge(anchor)
  }
  function step(direction) {
    if (direction > 0 && position.value.scale === 1) enlarge({ x: 0, y: 0 })
    else
      change(
        direction < 0 && position.value.scale < 1.8
          ? 1
          : position.value.scale * (direction > 0 ? 1.6 : 1 / 1.6),
      )
  }
  function doubleClick(event) {
    if (
      event.sourceCapabilities?.firesTouchEvents ||
      event.target.closest('button')
    )
      return
    event.preventDefault()
    toggle(local(event.clientX, event.clientY))
  }
  function pointerDown(event) {
    if (
      event.pointerType === 'touch' ||
      event.button !== 0 ||
      position.value.scale <= 1 ||
      event.target.closest('button')
    )
      return
    event.preventDefault()
    frame.value.focus({ preventScroll: true })
    mouse = {
      id: event.pointerId,
      x: event.clientX,
      y: event.clientY,
      start: position.value,
    }
    dragging.value = true
    frame.value.setPointerCapture(event.pointerId)
  }
  function pointerMove(event) {
    if (!mouse || mouse.id !== event.pointerId) return
    position.value = boundImage(
      {
        ...mouse.start,
        x: mouse.start.x + event.clientX - mouse.x,
        y: mouse.start.y + event.clientY - mouse.y,
      },
      geometry.value,
    )
  }
  function pointerEnd(event) {
    if (!mouse || mouse.id !== event.pointerId) return
    mouse = null
    dragging.value = false
    if (frame.value?.hasPointerCapture(event.pointerId))
      frame.value.releasePointerCapture(event.pointerId)
  }
  function touchSnapshot(touches) {
    const first = touches[0],
      second = touches[1] || first
    return {
      point: local(
        (first.clientX + second.clientX) / 2,
        (first.clientY + second.clientY) / 2,
      ),
      distance: Math.hypot(
        first.clientX - second.clientX,
        first.clientY - second.clientY,
      ),
    }
  }
  function touchStart(event) {
    if (
      !enabled() ||
      (event.target.closest('button') && event.touches.length < 2)
    )
      return
    const snapshot = touchSnapshot(event.touches)
    gesture = {
      ...snapshot,
      start: position.value,
      count: event.touches.length,
      moved: false,
    }
    if (event.touches.length > 1 || position.value.scale > 1) {
      if (event.cancelable) event.preventDefault()
      dragging.value = true
      if (event.touches.length > 1) tap = null
    }
  }
  function touchMove(event) {
    if (!gesture || !event.touches.length) return
    const snapshot = touchSnapshot(event.touches)
    const dx = snapshot.point.x - gesture.point.x,
      dy = snapshot.point.y - gesture.point.y
    if (Math.hypot(dx, dy) > 8 || event.touches.length > 1) gesture.moved = true
    if (event.touches.length < 2 && position.value.scale <= 1) return // Keep ordinary chat scrolling native.
    if (event.cancelable) event.preventDefault()
    dragging.value = true
    const next =
      gesture.count > 1 && gesture.distance > 0
        ? (gesture.start.scale * snapshot.distance) / gesture.distance
        : gesture.start.scale
    const zoomed = zoomImage(gesture.start, next, gesture.point, geometry.value)
    position.value = boundImage(
      { ...zoomed, x: zoomed.x + dx, y: zoomed.y + dy },
      geometry.value,
    )
  }
  function touchEnd(event) {
    if (!gesture) return
    if (event.touches.length) {
      touchStart(event)
      gesture.moved = true
      return
    }
    if (!gesture.moved && gesture.count === 1) {
      const now = performance.now(),
        point = gesture.point
      if (
        tap &&
        now - tap.time < 300 &&
        Math.hypot(tap.point.x - point.x, tap.point.y - point.y) < 24
      ) {
        toggle(point)
        tap = null
      } else tap = { time: now, point }
    } else tap = null
    gesture = null
    dragging.value = false
  }
  function touchCancel() {
    gesture = tap = null
    dragging.value = false
  }
  function wheel(event) {
    if (!event.ctrlKey || !enabled()) return
    event.preventDefault()
    change(
      position.value.scale *
        Math.exp(-Math.max(-100, Math.min(100, event.deltaY)) * 0.01),
      local(event.clientX, event.clientY),
    )
  }
  function keydown(event) {
    if (event.target !== frame.value || !enabled()) return
    if (event.key === '+' || event.key === '=') step(1)
    else if (event.key === '-') step(-1)
    else if (event.key === '0') reset()
    else if (
      position.value.scale > 1 &&
      ['ArrowLeft', 'ArrowRight', 'ArrowUp', 'ArrowDown'].includes(event.key)
    ) {
      const { x, y, scale } = position.value
      position.value = boundImage(
        {
          scale,
          x:
            x +
            (event.key === 'ArrowLeft'
              ? 60
              : event.key === 'ArrowRight'
                ? -60
                : 0),
          y:
            y +
            (event.key === 'ArrowUp'
              ? 60
              : event.key === 'ArrowDown'
                ? -60
                : 0),
        },
        geometry.value,
      )
    } else return
    event.preventDefault()
  }

  watch(
    frame,
    (el) => {
      observer?.disconnect()
      cancelGestures()
      if (!el) return
      observer = new ResizeObserver(measure)
      observer.observe(el)
      measure()
    },
    { flush: 'post' },
  )
  onScopeDispose(() => {
    observer?.disconnect()
    cancelGestures()
  })
  return {
    position,
    geometry,
    dragging,
    mediaStyle,
    measure,
    reset,
    cancelGestures,
    step,
    doubleClick,
    pointerDown,
    pointerMove,
    pointerEnd,
    touchStart,
    touchMove,
    touchEnd,
    touchCancel,
    wheel,
    keydown,
  }
}
