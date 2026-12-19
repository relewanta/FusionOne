// The server validates/configures the custom scheme and escapes the manual link.
// This same-origin external script works with shipped script-src 'self'; tokens
// stay in the private HTML link, never in executable code, logs or referrers.
(() => {
  const link = document.getElementById('vpn-import')
  const target = link?.getAttribute('href')
  const match = typeof target === 'string' && /^([a-z][a-z0-9+.-]*):\/\//i.exec(target)
  if (!match || ['http', 'https', 'javascript', 'vbscript', 'data', 'file', 'ftp', 'blob', 'about'].includes(match[1].toLowerCase())) return
  setTimeout(() => window.location.assign(target), 150)
})()
