import { userApi } from '@/api'
const synced = new Map(),
  pending = new Map()
export function detectedTimezone() {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || ''
  } catch {
    return ''
  }
}
// Only an IANA timezone is sent, never a device fingerprint. Latest successful
// device visit wins; failed requests can retry on the next visit.
export async function syncNotificationTimezone(userId) {
  const zone = detectedTimezone()
  if (!userId || !zone || synced.get(userId) === zone) return
  const key = `${userId}:${zone}`
  if (pending.has(key)) return pending.get(key)
  const request = userApi
    .syncNotificationTimezone(zone)
    .then(() => synced.set(userId, zone))
    .catch(() => {})
    .finally(() => pending.delete(key))
  pending.set(key, request)
  return request
}
