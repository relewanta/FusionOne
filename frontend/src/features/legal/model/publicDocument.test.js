import { describe, expect, it } from 'vitest'
import {
  legalDocumentPath,
  legalDocumentTitle,
  legalDocumentUrl,
  validLegalDocument,
} from './publicDocument.js'

const version = 'a'.repeat(64)

describe('public canonical legal routes', () => {
  it('maps published canonical URLs to stable public pages', () => {
    const source = `/api/public/legal/${version}/terms`
    expect(legalDocumentPath(source)).toBe('/documents/terms')
    expect(legalDocumentUrl(source, 'https://kalitka.stream/')).toBe(
      'https://kalitka.stream/documents/terms',
    )
  })

  it('rejects unknown routes and validates revision links', () => {
    expect(legalDocumentPath(`/api/public/legal/${version}/unknown`)).toBe('')
    expect(validLegalDocument('terms', version)).toBe(true)
    expect(validLegalDocument('terms', 'current')).toBe(false)
    expect(legalDocumentTitle('privacy')).toBe('Политика конфиденциальности')
  })
})
