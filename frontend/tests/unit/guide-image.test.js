import test from 'node:test'
import assert from 'node:assert/strict'
import { insertGuideImage,guideImagePreview } from '../../src/utils/guideImage.js'
import { guideBlocks } from '../../src/features/help/content.js'
test('uploaded image insertion preserves current text, adds dimensions and private preview mapping',()=>{
 const url='/api/web/guide-images/12345678-1234-4234-8234-123456789abc'
 const inserted=insertGuideImage('Первый абзац.\n\nВторой.',15,{url,width:540,height:9109},'Скриншот [1].png')
 assert(inserted.body.includes('![Скриншот  1]('+url+' =540x9109)'))
 assert.equal(inserted.body.slice(inserted.cursor),'Второй.')
 const image=guideBlocks(inserted.body).find(b=>b.type==='image');assert.equal(image.width,540);assert.equal(image.height,9109);assert.equal(image.src,url)
 assert.equal(guideImagePreview(url),url.replace('/api/web/','/api/admin/'))
 assert.equal(guideImagePreview('/api/files/private-image'),'/api/files/private-image')
 assert.equal(guideImagePreview('https://example.test/image.jpg'),'https://example.test/image.jpg')
})
