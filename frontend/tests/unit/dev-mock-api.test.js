import assert from 'node:assert/strict'
import test from 'node:test'
import { createDevMockApiPlugin } from '../visual-preview/dev-mock-api.js'

test('DEV Mock API runs only in the Vite development server', () => {
  assert.equal(createDevMockApiPlugin().apply, 'serve')
})
