function sameRecord(left, right) {
  if (left === right) return true
  if (!left || !right) return false
  const leftKeys = Object.keys(left)
  const rightKeys = Object.keys(right)
  return (
    leftKeys.length === rightKeys.length &&
    leftKeys.every(
      (key) => Object.hasOwn(right, key) && left[key] === right[key],
    )
  )
}

export function sameSupportState(left, right) {
  return sameRecord(left, right)
}

export function mergeSupportMessages(current, incoming) {
  if (!Array.isArray(incoming) || !incoming.length) return current

  const byID = new Map(current.map((message) => [message.id, message]))
  for (const message of incoming) byID.set(message.id, message)
  const next = [...byID.values()].sort((left, right) => left.id - right.id)

  if (
    current.length === next.length &&
    current.every((message, index) => sameRecord(message, next[index]))
  )
    return current

  return next
}
