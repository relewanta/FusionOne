import { userApi } from '@/api'

const recorded = new Set()
const pending = new Set()
// Count authenticated visits, not button impressions. A token from another
// account never updates that account's history on the server.
export async function recordNotificationAttribution(userId) {
  const token = new URLSearchParams(window.location.search).get('notice')
  if (
    !userId ||
    !token ||
    !/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(
      token,
    )
  )
    return
  const key = `${userId}:${token}`
  if (recorded.has(key) || pending.has(key)) return
  pending.add(key)
  try {
    await userApi.recordNotificationOpen(token)
    recorded.add(key)
  } catch {
    /* An unavailable counter must never prevent opening the account. */
  } finally {
    pending.delete(key)
  }
}
