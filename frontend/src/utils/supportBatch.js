export const SUPPORT_BATCH_COUNT = 10
export const SUPPORT_BATCH_BYTES = 200 * 1024 * 1024

// Snapshot every request before sending. A partial retry preserves both its
// original caption and key; acknowledged entries are removed by the caller.
export function supportBatch(
  items,
  text,
  requests,
  makeID = () => crypto.randomUUID(),
) {
  if (items.length) requests.delete('text')
  const entries = items.length ? items : [null]
  return entries.map((item, index) => {
    const key = item?.id || 'text'
    let request = requests.get(key)
    if (!request || (!item && request.text !== text)) {
      request = { id: makeID(), text: index ? '' : text }
      requests.set(key, request)
    }
    return { item, key, request }
  })
}
