import test from 'node:test'
import assert from 'node:assert/strict'
import {
  photoSize,
  inspectPhoto,
  prepareSupportPhoto,
} from '../../src/utils/supportPhoto.js'

test('camera photos fit 2560 px without upscaling; screenshots preserve pixels', () => {
  assert.deepEqual(photoSize(4032, 3024, 'image/jpeg'), {
    width: 2560,
    height: 1920,
  })
  assert.deepEqual(photoSize(3024, 4032, 'image/jpeg'), {
    width: 1920,
    height: 2560,
  })
  assert.deepEqual(photoSize(640, 480, 'image/jpeg'), {
    width: 640,
    height: 480,
  })
  assert.deepEqual(photoSize(1080, 6000, 'image/png'), {
    width: 1080,
    height: 6000,
  })
})

test('non-image, small, animated WebP and existing documents retain the same File identity', async () => {
  for (const name of [
    'photo.jpg',
    'clip.mp4',
    'animation.webp',
    'document.pdf',
    'archive.zip',
  ]) {
    const file = new File(
      [new Uint8Array(name === 'photo.jpg' ? 20 : 300_000)],
      name,
    )
    assert.equal((await prepareSupportPhoto(file)).file, file)
  }
})

test('malformed image headers and unsupported formats cannot allocate a canvas', async () => {
  for (let n = 0; n < 64; n++)
    assert.equal(inspectPhoto(new ArrayBuffer(n)), null)
  const file = new File([new Uint8Array(300_000)], 'broken.jpg')
  assert.equal((await prepareSupportPhoto(file)).file, file)
})

test('already cancelled preparations reject and do not touch a file', async () => {
  const controller = new AbortController()
  controller.abort()
  await assert.rejects(
    prepareSupportPhoto(new File(['test'], 'test.jpg'), {
      signal: controller.signal,
    }),
    { name: 'AbortError' },
  )
})

test('animated PNG remains animated, oversized PNG stays original without decoding', async () => {
  function png(width, height, animated = false) {
    const bytes = new Uint8Array(300_000),
      v = new DataView(bytes.buffer)
    v.setUint32(0, 0x89504e47)
    v.setUint32(4, 0x0d0a1a0a)
    v.setUint32(8, 13)
    v.setUint32(12, 0x49484452)
    v.setUint32(16, width)
    v.setUint32(20, height)
    v.setUint32(33, 0)
    v.setUint32(37, animated ? 0x6163544c : 0x49444154)
    return new File([bytes], 'capture.png', { type: 'image/png' })
  }
  const animated = png(1080, 2400, true),
    huge = png(40_000, 40_000)
  assert.equal((await prepareSupportPhoto(animated)).file, animated)
  assert.equal((await prepareSupportPhoto(huge)).file, huge)
})

test('long JPEG screenshots keep their width and readable text', () => {
  assert.deepEqual(photoSize(1080, 6000, 'image/jpeg'), {
    width: 1080,
    height: 6000,
  })
})

function jpegHeader(width, height) {
  const bytes = new Uint8Array(300_000),
    v = new DataView(bytes.buffer)
  v.setUint16(0, 0xffd8)
  v.setUint16(2, 0xffc0)
  v.setUint16(4, 8)
  v.setUint8(6, 8)
  v.setUint16(7, height)
  v.setUint16(9, width)
  return new File([bytes], 'long.jpg', { type: 'image/jpeg' })
}

test('very long JPG goes to bounded server processing without allocating a canvas', async () => {
  const file = jpegHeader(1024, 20000)
  const result = await prepareSupportPhoto(file)
  assert.equal(result.reason, 'server')
  assert.equal(result.file, file)
  const oversized = jpegHeader(1024, 60000)
  assert.equal((await prepareSupportPhoto(oversized)).reason, 'original')
})

test('a small attachment needs no compression', async () => {
  const file = new File([new Uint8Array(13196)], '21699.jpg', {
    type: 'image/jpeg',
  })
  assert.equal((await prepareSupportPhoto(file)).reason, 'small')
})

test('animated WebP is detected before decoding a still image', () => {
  const data = new Uint8Array(30),
    view = new DataView(data.buffer)
  view.setUint32(0, 0x52494646)
  view.setUint32(8, 0x57454250)
  view.setUint32(12, 0x56503858)
  view.setUint8(20, 2)
  assert.equal(inspectPhoto(data.buffer), null)
  view.setUint8(20, 0)
  view.setUint8(24, 99)
  view.setUint8(27, 199)
  assert.deepEqual(inspectPhoto(data.buffer), {
    width: 100,
    height: 200,
    type: 'image/webp',
  })
})
