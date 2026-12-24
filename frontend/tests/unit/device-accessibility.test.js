import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const source = readFileSync(
  new URL(
    '../../src/features/account/components/R1DevicePanel.vue',
    import.meta.url,
  ),
  'utf8',
)

test('shared device capacity exposes its accessible progress value', () => {
  assert.match(source, /role="progressbar"/)
  assert.match(source, /aria-label="Занятые места"/)
  assert.match(source, /:aria-valuemin="0"/)
  assert.match(source, /:aria-valuemax="Math\.max\(1, data\.limit\)"/)
  assert.match(source, /:aria-valuenow="Math\.min\(data\.used, data\.limit\)"/)
  assert.match(
    source,
    /:aria-valuetext="`\$\{data\.used\} из \$\{data\.limit\} устройств`"/,
  )
  assert.match(source, /aria-hidden="true"/)
})

test('shared device loading state and unbind control have accessible names', () => {
  assert.match(source, /aria-label="Загружаем устройства"/)
  assert.match(source, /aria-busy="true"/)
  assert.match(
    source,
    /:aria-label="`Удалить \$\{deviceName\(device, index\)\}`"/,
  )
})
