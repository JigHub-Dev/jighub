import { test } from 'node:test'
import assert from 'node:assert/strict'
import { trozos, entre } from '../src/js/color-diff.js'

const texto = (p) => p.map(([t]) => t).join('')

test('reparte la línea según sus tramos y deja la cola sin color', () => {
  assert.deepEqual(trozos('func f() {', '4k1 1nf'), [['func', 'k'], [' ', ''], ['f', 'nf'], ['() {', '']])
})

test('sin tramos, la línea entera y sin clase', () => {
  assert.deepEqual(trozos('<b>hola</b>', undefined), [['<b>hola</b>', '']])
  assert.deepEqual(trozos('x', ''), [['x', '']])
})

test('tramos que no casan no quitan ni repiten texto, y una clase desconocida no sale', () => {
  for (const hl of ['99s', '1k99999m', 'xx', '2zz3s', '0k0k2s']) assert.equal(texto(trozos('abcdef', hl)), 'abcdef', hl)
  assert.deepEqual(trozos('ab', '2onload'), [['ab', '']])
})

test('los largos cuentan como JavaScript: un emoji vale dos', () => {
  assert.deepEqual(trozos('"😀" x', '4s'), [['"😀"', 's'], [' x', '']])
})

test('entre recorta los trozos para envolver una coincidencia de la búsqueda', () => {
  const p = trozos('func main', '4k1 4nf')
  assert.deepEqual(entre(p, 2, 7), [['nc', 'k'], [' ', ''], ['ma', 'nf']])
  assert.equal(texto(entre(p, 0, 2)) + texto(entre(p, 2, 7)) + texto(entre(p, 7, 9)), 'func main')
})
