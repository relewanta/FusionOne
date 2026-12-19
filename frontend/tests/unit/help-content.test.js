import test from 'node:test'
import assert from 'node:assert/strict'
import { parseFaq, serializeFaq, normalizeSearch, safeGuideUrl } from '../../src/features/help/content.js'
test('FAQ collection preserves answers and literal text without a section introduction', () => {
 const source = 'Введение\n<b>Оплата?</b>\nПервый ответ<br>Вторая строка\n<b>ОПЛАТА?</b>\nДругой ответ\n<b>Устройства?</b>\nТри устройства'
 assert.deepEqual(parseFaq(source), { items: [{ q: 'Оплата?', a: 'Первый ответ\nВторая строка' }, { q: 'Устройства?', a: 'Три устройства' }] })
 const item = { q: 'Почему 1 < 2 & 3 > 2?', a: 'Текст <b> без HTML &amp;\nВторая строка' }
 assert.deepEqual(parseFaq(serializeFaq([item])), { items: [item] })
 assert.deepEqual(parseFaq(''), { items: [] })
 assert.equal(normalizeSearch('  ЕЩЁ  Устройства '), 'еще устройства')
})
test('published guides reject active link schemes', () => {
 for(const value of ['javascript:alert(1)','data:text/html,x','//evil.test','/\\evil.test','https://name:pass@evil.test','https://test.test/\npath']) assert.equal(safeGuideUrl(value),'')
 assert.equal(safeGuideUrl('/download/app.apk'),'/download/app.apk')
 assert.equal(safeGuideUrl('https://example.test/app'),'https://example.test/app')
})


test('article Markdown is structured safely, with links, screenshots and headings', async () => {
 const { guideBlocks, guideInline } = await import('../../src/features/help/content.js')
 const blocks = guideBlocks('## Установка\n\n1. Откройте магазин.\n2. Установите приложение.\n\n![Экран настройки](https://example.test/image.webp)\n\n<script>alert(1)</script>\n\n```\n<code>\n```')
 assert.equal(blocks[0].id,'section-1');assert.equal(blocks[1].type,'ol');assert.equal(blocks[1].items.length,2)
 assert.equal(blocks[2].type,'image');assert.equal(blocks[3].text,'<script>alert(1)</script>');assert.equal(blocks[4].type,'code')
 assert(guideInline('[Магазин](https://example.test/app)').some(p=>p.type==='a'))
 assert(guideInline('[bad](javascript:alert)').every(p=>p.type!=='a'))
 assert(guideInline('[bad](//evil.test)').every(p=>p.type!=='a'))
 assert(guideInline('**Важно** и `код`').some(p=>p.type==='strong'))
})
