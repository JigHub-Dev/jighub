import { test } from 'node:test'
import assert from 'node:assert/strict'
import { conserva, igualan } from '../src/islands/editor-color.js'

test('las líneas que no cambian conservan su color', () => {
  const antes = ['func a() {', '  return 1', '}']
  const tramos = ['4k', '2 6k', '']
  assert.deepEqual(conserva(antes, tramos, ['func a() {', '  return 2', '}']), ['4k', '', ''])
  assert.deepEqual(conserva(antes, tramos, ['// a', ...antes]), ['', ...tramos])
  assert.deepEqual(conserva(antes, tramos, ['func a() {', '}']), ['4k', ''])
})

test('ninguna línea se cuenta dos veces', () => {
  assert.deepEqual(igualan(['x', 'x'], ['x', 'x', 'x']), [2, 0])
  assert.deepEqual(conserva(['x', 'x'], ['1k', '1s'], ['x', 'x', 'x']), ['1k', '1s', ''])
})
