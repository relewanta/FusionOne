import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  supportBatch,
} from '../../src/utils/supportBatch.js'
test('partial retries preserve each request key and caption without repeating acknowledged files', () => {
  const files = ['one', 'two', 'three'].map((id) => ({
    id,
    file: { name: id },
  }))
  const requests = new Map()
  let sequence = 0
  const first = supportBatch(files, 'Описание', requests, () =>
    String(++sequence),
  )
  assert.deepEqual(
    first.map((entry) => entry.request.text),
    ['Описание', '', ''],
  )
  requests.delete('one')
  const retry = supportBatch(files.slice(1), 'Новый черновик', requests, () =>
    String(++sequence),
  )
  assert.deepEqual(
    retry.map((entry) => entry.request.id),
    first.slice(1).map((entry) => entry.request.id),
  )
  assert.deepEqual(
    retry.map((entry) => entry.request.text),
    ['', ''],
  )
  assert.deepEqual(
    retry.map((entry) => entry.item.id),
    ['two', 'three'],
  )
  assert.equal(sequence, 3)
})
test('a changed text-only draft creates a new request, an unchanged retry keeps its key', () => {
  const requests = new Map()
  let sequence = 0
  const makeID = () => String(++sequence)
  const first = supportBatch([], 'Первое', requests, makeID)[0]
  assert.equal(
    supportBatch([], 'Первое', requests, makeID)[0].request.id,
    first.request.id,
  )
  assert.notEqual(
    supportBatch([], 'Другое', requests, makeID)[0].request.id,
    first.request.id,
  )
})
test('switching from a failed text draft to attachments abandons the old text-only key', () => {
  const requests = new Map()
  let sequence = 0
  const makeID = () => String(++sequence)
  const first = supportBatch([], 'Спасибо', requests, makeID)[0].request.id
  supportBatch([{ id: 'image', file: {} }], 'Спасибо', requests, makeID)
  assert.equal(requests.has('text'), false)
  assert.notEqual(
    supportBatch([], 'Спасибо', requests, makeID)[0].request.id,
    first,
  )
})
