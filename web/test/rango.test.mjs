// Se corre con: node --test web/test/
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { MAX_RANGO, rango, siguiente, clavesDe, clavesDeRango, dentro, primeraPosible, bloqueSugerencia } from '../src/js/rango.js'

const h = [K.hunk, 0, 0, '@@']
const ctx = (o, n) => [K.ctx, o, n, `c${n}`]
const del = (o) => [K.del, o, 0, `d${o}`]
const add = (n) => [K.add, 0, n, `a${n}`]
// Bloque 1: 1 sin cambios, 2 y 3 quitadas, 2 y 3 añadidas, 4 sin cambios. Bloque 2: 20 sin cambios.
const raw = [h, ctx(1, 1), del(2), del(3), add(2), add(3), ctx(4, 4), h, ctx(20, 20)]
const [, uno, d2, d3, a2, a3, cuatro, , veinte] = raw

test('en unificado el lado sale de las filas', () => {
  assert.deepEqual(rango(raw, uno, a3), { lado: 'n', desde: 1, hasta: 3, ultima: a3 })
  assert.deepEqual(rango(raw, d2, d3), { lado: 'o', desde: 2, hasta: 3, ultima: d3 })
  assert.equal(rango(raw, uno, d3).lado, 'o')
  assert.equal(rango(raw, cuatro, uno).lado, 'n')
})

test('en dos columnas el rango es de la columna, y hacia arriba vale igual', () => {
  assert.deepEqual(rango(raw, cuatro, uno, 'o'), { lado: 'o', desde: 1, hasta: 4, ultima: uno })
  assert.deepEqual(rango(raw, uno, cuatro, 'n'), { lado: 'n', desde: 1, hasta: 4, ultima: cuatro })
  assert.equal(rango(raw, d2, cuatro, 'n'), null)
})

test('un rango no sale de su bloque ni pasa del tope', () => {
  assert.equal(rango(raw, a2, veinte, 'n').hasta, 4)
  assert.equal(siguiente(raw, cuatro, 1), null)
  assert.equal(siguiente(raw, uno, 1, 'n'), a2)
  const largo = [h, ...Array.from({ length: MAX_RANGO + 50 }, (_, i) => add(i + 1))]
  assert.equal(rango(largo, largo[1], largo.at(-1)).hasta, MAX_RANGO)
  assert.equal(primeraPosible(largo, largo.at(-1), 'n'), 51)
  assert.equal(primeraPosible(raw, cuatro, 'n'), 1)
})

test('claves de las filas y del rango', () => {
  assert.deepEqual(clavesDe(uno), ['o1', 'n1'])
  assert.deepEqual(clavesDe(d2), ['o2'])
  assert.deepEqual(clavesDe(h), [])
  assert.deepEqual(clavesDeRango({ lado: 'n', desde: 2, hasta: 4 }), ['n2', 'n3', 'n4'])
  assert.equal(dentro({ lado: 'n', desde: 2, hasta: 3 }, d2), false)
  assert.equal(dentro({ lado: 'n', desde: 2, hasta: 3 }, a2), true)
})

test('la valla de la sugerencia no choca con la del texto', () => {
  assert.equal(bloqueSugerencia('a\nb'), '```suggestion\na\nb\n```')
  assert.equal(bloqueSugerencia('```js\nx\n```'), '````suggestion\n```js\nx\n```\n````')
})
