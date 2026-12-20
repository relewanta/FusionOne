import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  mergeSupportMessages,
  sameSupportState,
} from '../../src/utils/supportMessages.js'

test('unchanged polling results preserve the existing message array', () => {
  const current = [
    { id: 2, text: 'Здравствуйте', sender_type: 'user' },
    { id: 3, text: 'Добрый день', sender_type: 'admin' },
  ]

  assert.equal(
    mergeSupportMessages(current, [
      { sender_type: 'user', text: 'Здравствуйте', id: 2 },
      { sender_type: 'admin', text: 'Добрый день', id: 3 },
    ]),
    current,
  )
  assert.equal(mergeSupportMessages(current, []), current)
})

test('polling appends new messages and retains older history', () => {
  const current = [
    { id: 1, text: 'Первое', sender_type: 'user' },
    { id: 2, text: 'Второе', sender_type: 'admin' },
  ]
  const next = mergeSupportMessages(current, [
    { id: 2, text: 'Второе', sender_type: 'admin' },
    { id: 3, text: 'Новое', sender_type: 'user' },
  ])

  assert.notEqual(next, current)
  assert.deepEqual(
    next.map(({ id }) => id),
    [1, 2, 3],
  )
})

test('unchanged inbox state does not trigger a replacement', () => {
  assert.equal(
    sameSupportState(
      { unread_count: 1, latest_message_id: 7, ticket_status: 'open' },
      { ticket_status: 'open', latest_message_id: 7, unread_count: 1 },
    ),
    true,
  )
  assert.equal(
    sameSupportState(
      { unread_count: 1, latest_message_id: 7, ticket_status: 'open' },
      { unread_count: 2, latest_message_id: 7, ticket_status: 'open' },
    ),
    false,
  )
})
