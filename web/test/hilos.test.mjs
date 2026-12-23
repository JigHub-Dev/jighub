// Saltar entre comentarios sin resolver. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { abiertos, hilo } from '../src/js/hilos.js'

const h = (path, line, mas = {}) => ({ path, line, side: 'new', ...mas })
const hilos = [h('b.go', 3), h('a.go', 20), h('a.go', 5, { side: 'old' }), h('a.go', 9, { resolved: true }), h('a.go', 2, { outdated: true }), h('z.go', 1), h('b.go', 1, { cell: 'x' })]
const orden = ['a.go', 'b.go']
const da = (x) => x && `${x.path}:${x.lado}${x.n}`

test('solo los abiertos que se ven, en el orden de la lista', () => {
  assert.deepEqual(abiertos(hilos, orden).map(da), ['a.go:o5', 'a.go:n20', 'b.go:n3'])
})

test('adelante y atrás, pasando de archivo', () => {
  assert.equal(da(hilo(hilos, orden, { path: 'a.go' }, 1)), 'a.go:o5')
  assert.equal(da(hilo(hilos, orden, { path: 'a.go', lado: 'o', n: 5 }, 1)), 'a.go:n20')
  assert.equal(da(hilo(hilos, orden, { path: 'a.go', lado: 'n', n: 20 }, 1)), 'b.go:n3')
  assert.equal(hilo(hilos, orden, { path: 'b.go', lado: 'n', n: 3 }, 1), null)
  assert.equal(da(hilo(hilos, orden, { path: 'b.go' }, -1)), 'b.go:n3')
  assert.equal(da(hilo(hilos, orden, { path: 'b.go', lado: 'n', n: 3 }, -1)), 'a.go:n20')
})

test('el de un archivo entero va antes que sus líneas', () => {
  const con = [h('b.go', 3), h('b.go', 0)]
  assert.deepEqual(abiertos(con, orden).map(da), ['b.go:n0', 'b.go:n3'])
  assert.equal(da(hilo(con, orden, { path: 'b.go' }, 1)), 'b.go:n0')
  assert.equal(da(hilo(con, orden, { path: 'b.go', lado: 'n', n: 0 }, 1)), 'b.go:n3')
  assert.equal(da(hilo(con, orden, { path: 'b.go', lado: 'n', n: 3 }, -1)), 'b.go:n0')
})
