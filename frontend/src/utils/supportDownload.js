// Stream browser downloads with the existing session, without blob copies.
// Telegram receives a short-lived capability for the requested attachment.
export function supportDownloadTarget(src, origin) {
  try {
    const url = new URL(src, origin)
    if (
      !['http:', 'https:'].includes(url.protocol) ||
      url.username ||
      url.password
    )
      return null
    const privatePath =
      url.origin === origin && /^\/api\/files\/[^/]+$/.test(url.pathname)
        ? url.pathname
        : null
    if (privatePath) {
      url.search = '?download=1'
      url.hash = ''
    }
    return { href: url.href, privatePath }
  } catch {
    return null
  }
}

export function validSupportDownloadLink(raw, origin, privatePath) {
  try {
    const url = new URL(raw, origin)
    return url.origin === origin &&
      url.pathname === privatePath &&
      url.searchParams.get('download') === '1' &&
      !!url.searchParams.get('ticket')
      ? url.href
      : null
  } catch {
    return null
  }
}
