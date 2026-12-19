// Sheets may close together when checkout changes the route. Keep the original
// body state until the last sheet releases its lock, regardless of close order.
const locks = new Set()
let previousOverflow = ''
export function lockBodyScroll() {
  const token = Symbol('sheet')
  if (!locks.size) previousOverflow = document.body.style.overflow
  locks.add(token)
  document.body.style.overflow = 'hidden'
  return () => {
    if (!locks.delete(token)) return
    if (!locks.size) document.body.style.overflow = previousOverflow
  }
}
