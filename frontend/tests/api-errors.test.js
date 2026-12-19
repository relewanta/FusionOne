import test from 'node:test'
import assert from 'node:assert/strict'
import { normalizeApiError } from '../src/api/errors.js'

test('published tariff edit explains the required safe pause', () => {
  const error = normalizeApiError({
    response: { status: 409, data: { error: 'pause_tariff_before_edit' } },
  })
  assert.equal(error.status, 409)
  assert.equal(error.code, 'pause_tariff_before_edit')
  assert.match(error.message, /нельзя менять во время продаж/)
  assert.match(error.message, /будет приостановлен/)
})

test('stale tariff revisions are distinguished from service failures', () => {
  const error = normalizeApiError({
    response: { status: 409, data: { error: 'tariff_revision_conflict' } },
  })
  assert.equal(error.status, 409)
  assert.equal(error.code, 'tariff_revision_conflict')
  assert.match(error.message, /изменился после открытия редактора/)
})

test('unknown conflict responses are not presented as service outages', () => {
  const error = normalizeApiError({
    response: { status: 409, data: { error: 'another_conflict' } },
  })
  assert.equal(error.status, 409)
  assert.equal(error.code, 'another_conflict')
  assert.match(error.message, /текущем состоянии/)
  assert.doesNotMatch(error.message, /временно недоступен/)
})
