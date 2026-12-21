import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const source = readFileSync(new URL('../../src/miniapp/views/DevicesView.vue', import.meta.url), 'utf8')

test('device capacity has an accessible progress value and announcement', () => {
  assert.match(source, /role="progressbar" aria-label="Использование лимита устройств"/)
  assert.match(source, /:aria-valuemin="0"/)
  assert.match(source, /:aria-valuemax="Math\.max\(deviceLimit, 1\)"/)
  assert.match(source, /:aria-valuenow="Math\.min\(devices\.length, Math\.max\(deviceLimit, 1\)\)"/)
  assert.match(source, /:aria-valuetext="`\$\{devices\.length\} из \$\{deviceLimit\} устройств`"/)
  assert.match(source, /aria-live="polite"/)
  assert.match(source, /aria-hidden="true" class="h-1\.5 flex-1/)
})

test('device loading state and icon-only unbind action have accessible names', () => {
  assert.match(source, /import AccountLoader from '@\/components\/account\/AccountLoader\.vue'/)
  assert.match(source, /<AccountLoader v-if="loading" label="Загружаем устройства…" \/>/)
  assert.match(source, /:aria-label="'Отвязать ' \+ \(device\.Name \|\| 'устройство ' \+ \(index \+ 1\)\)"/)
})
