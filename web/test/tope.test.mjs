import { test } from 'node:test'
import assert from 'node:assert/strict'
import { sobran } from '../src/js/tope.js'

test('el tope se cuenta en bytes, como en el servidor', () => {
  assert.equal(sobran('a'.repeat(40960)), 0)
  assert.equal(sobran('á'.repeat(20481)), 2)
  assert.equal(sobran('  ' + 'a'.repeat(40960) + '\n\n'), 0)
})
