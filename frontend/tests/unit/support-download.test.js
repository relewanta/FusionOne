import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  supportDownloadTarget,
  validSupportDownloadLink,
} from '../../src/utils/supportDownload.js'
const origin = 'https://my.example.test'
test('private downloads use attachment mode without retaining a stale ticket', () => {
  assert.deepEqual(
    supportDownloadTarget('/api/files/one?ticket=expired#photo', origin),
    {
      href: origin + '/api/files/one?download=1',
      privatePath: '/api/files/one',
    },
  )
  const external = supportDownloadTarget(
    'https://cdn.example.test/image.png',
    origin,
  )
  assert.equal(external.privatePath, null)
  for (const bad of [
    'javascript:alert(1)',
    'data:text/html,private',
    'https://user:pass@example.test/a',
  ])
    assert.equal(supportDownloadTarget(bad, origin), null)
})
test('native downloads only accept a signed URL for this attachment and origin', () => {
  const path = '/api/files/one'
  assert.equal(
    validSupportDownloadLink(
      path + '?download=1&ticket=temporary',
      origin,
      path,
    ),
    origin + path + '?download=1&ticket=temporary',
  )
  for (const bad of [
    'https://other.test/api/files/one?download=1&ticket=t',
    '/api/files/two?download=1&ticket=t',
    '/api/files/one?download=link&ticket=t',
    '/api/files/one?download=1',
  ])
    assert.equal(validSupportDownloadLink(bad, origin, path), null)
})
