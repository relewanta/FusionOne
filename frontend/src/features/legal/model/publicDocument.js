const legalKinds = new Set(['terms', 'rules', 'privacy'])

export function legalDocumentPath(value) {
  const match =
    /^\/api\/public\/legal\/([a-f0-9]{64})\/(terms|rules|privacy)$/.exec(
      String(value || ''),
    )
  return match ? `/documents/${match[2]}` : ''
}

export function legalDocumentUrl(value, landingUrl = '') {
  const path = legalDocumentPath(value)
  if (!path) return ''
  const base = String(landingUrl || '').replace(/\/$/, '')
  return base ? `${base}${path}` : path
}

export function validLegalDocument(kind, version) {
  return legalKinds.has(kind) && /^[a-f0-9]{64}$/.test(version || '')
}

export function legalDocumentTitle(kind) {
  return (
    {
      terms: 'Пользовательское соглашение и оферта',
      rules: 'Правила использования',
      privacy: 'Политика конфиденциальности',
    }[kind] || ''
  )
}
