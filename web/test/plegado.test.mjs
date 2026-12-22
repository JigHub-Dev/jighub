import test from 'node:test'
import assert from 'node:assert/strict'
import { sangria, bloques } from '../src/js/plegado.js'

const de = (codigo) => [...bloques(codigo.split('\n').map((l) => sangria(l)))]
const orden = (b) => b.sort((x, y) => x[0] - y[0])

test('el sangrado cuenta columnas y las líneas en blanco no tienen', () => {
  assert.equal(sangria('a'), 0)
  assert.equal(sangria('    a'), 4)
  assert.equal(sangria('\ta'), 4)
  assert.equal(sangria('  \ta'), 4) // el tabulador llega hasta la columna siguiente
  assert.equal(sangria(''), -1)
  assert.equal(sangria('   \r\n'), -1)
})

test('un bloque acaba antes de la llave que lo cierra y sin las líneas en blanco del final', () => {
  const codigo = ['func a() {', '\tif x {', '\t\ty()', '', '\t\tz()', '\t}', '}', '', 'var b = 1'].join('\n')
  assert.deepEqual(orden(de(codigo)), [[0, 5], [1, 4]])
})

test('por sangría: los bloques llegan hasta el final del archivo', () => {
  assert.deepEqual(orden(de('a:\n  b:\n    c\n\n')), [[0, 2], [1, 2]])
})

test('sin sangrado no hay nada que plegar', () => {
  assert.deepEqual(de('a\nb\n\nc'), [])
  assert.deepEqual(de(''), [])
})
