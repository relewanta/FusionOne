import test from 'node:test'
import assert from 'node:assert/strict'
import { effectScope } from 'vue'
import { useSupportUpload } from '../../src/composables/useSupportUpload.js'
import { imageGeometry, boundImage, zoomImage } from '../../src/utils/imageZoom.js'

test('upload completion waits for the server; late transport events cannot change it', () => {
  const scope = effectScope(), flow = scope.run(useSupportUpload)
  try {
    const attempt = flow.begin(true)
    attempt.onUploadProgress({ loaded: 50, total: 100 })
    assert.equal(flow.upload.value.percent, 50)
    attempt.onUploadProgress({ loaded: 100, total: 100 })
    assert.equal(flow.upload.value.phase, 'processing')
    attempt.complete()
    attempt.onUploadProgress({ loaded: 20, total: 100 })
    assert.equal(flow.upload.value.phase, 'sent')
  } finally { scope.stop() }
})

test('unknown lengths are indeterminate; resets isolate conversations and retries', () => {
  const scope = effectScope(), flow = scope.run(useSupportUpload)
  try {
    const old = flow.begin(true)
    old.onUploadProgress({ loaded: 500 })
    assert.equal(flow.upload.value.percent, null)
    const current = flow.begin(true)
    old.complete(); old.onUploadProgress({ loaded: 1000, total: 1000 }); old.fail()
    assert.equal(flow.upload.value.loaded, 0)
    current.onUploadProgress({ loaded: 50, total: 100 })
    current.onUploadProgress({ loaded: 20, total: 100 })
    assert.equal(flow.upload.value.percent, 50)
    current.fail()
    assert.equal(flow.upload.value.phase, 'idle')
    scope.stop()
    current.complete()
    assert.equal(flow.upload.value.phase, 'idle')
  } finally { scope.stop() }
})

test('only a valid committed attachment summary changes the displayed saved size', () => {
  const scope = effectScope(), flow = scope.run(useSupportUpload)
  try {
    const attempt = flow.begin(true)
    const summary = { original_size: 3_000_000, stored_size: 600_000, mime_type: 'video/mp4', file_name: 'video.mp4' }
    attempt.complete(summary)
    assert.deepEqual(flow.upload.value.attachment, summary)
    attempt.complete({ ...summary, stored_size: 1 })
    assert.equal(flow.upload.value.attachment.stored_size, 600_000)
    flow.begin(true).complete({ original_size: Infinity, stored_size: -1 })
    assert.equal(flow.upload.value.attachment, null)
  } finally { scope.stop() }
})

test('a 540 × 9109 screenshot can be read at full frame width, without empty edges', () => {
  const g = imageGeometry(264, 198, 540, 9109)
  assert(g.fitWidth > 20)
  assert(g.maxScale >= g.fitWidth)
  const top = boundImage({ scale: g.fitWidth, x: 999999, y: 999999 }, g)
  assert(Math.abs(top.x) < .001)
  assert(Math.abs(g.baseWidth * top.scale - 264) < .001)
  assert(Math.abs(top.y - (g.baseHeight * top.scale - 198) / 2) < .001)
  const bottom = boundImage({ ...top, y: -999999 }, g)
  assert.equal(bottom.y, -top.y)
  assert.deepEqual(boundImage({ scale: 0, x: 999, y: -999 }, g), { scale: 1, x: 0, y: 0 })
})

test('zoom keeps the pointed image pixel anchored, then clamps panning and scale', () => {
  const g = imageGeometry(300, 225, 1200, 900)
  const anchor = { x: 40, y: -20 }
  const p = zoomImage({ scale: 1, x: 0, y: 0 }, 2, anchor, g)
  assert.equal((anchor.x - p.x) / p.scale, anchor.x)
  assert.equal((anchor.y - p.y) / p.scale, anchor.y)
  assert.deepEqual(boundImage({ scale: 100, x: -99999, y: 99999 }, g), { scale: 6, x: -750, y: 562.5 })
  assert.equal(imageGeometry(0, 0, 0, 0).maxScale, 1)
})
