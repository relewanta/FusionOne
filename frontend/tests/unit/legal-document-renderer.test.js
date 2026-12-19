import test from 'node:test'
import assert from 'node:assert/strict'
import { renderLegalDocument } from '../../src/features/legal/renderLegalDocument.js'

test('legal renderer formats headings, paragraphs, lists, quotes and tables', () => {
  const html = renderLegalDocument(
    `# Оферта\n\nТекст **важного** условия.\n\n- Первый пункт\n- Второй пункт\n\n> Примечание\n\n| Поле | Значение |\n| --- | --- |\n| Срок | 30 дней |`,
  )
  assert.match(html, /<h1>Оферта<\/h1>/)
  assert.match(html, /<strong>важного<\/strong>/)
  assert.match(html, /<ul><li>Первый пункт<\/li><li>Второй пункт<\/li><\/ul>/)
  assert.match(html, /<blockquote>Примечание<\/blockquote>/)
  assert.match(html, /<table>/)
  assert.match(html, /<td>30 дней<\/td>/)
})

test('legal renderer escapes markup and only emits safe links', () => {
  const html = renderLegalDocument(
    '<img src=x onerror=alert(1)> [ссылка](javascript:alert(1)) [сайт](https://example.org/legal)',
  )
  assert.match(html, /&lt;img src=x onerror=alert\(1\)&gt;/)
  assert.doesNotMatch(html, /<img|javascript:/)
  assert.match(
    html,
    /<a href="https:\/\/example.org\/legal" target="_blank" rel="noopener noreferrer">сайт<\/a>/,
  )
})
