// Saltar entre cambios. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { inicios, salto } from '../src/js/saltos.js'

const filas = (...tipos) => tipos.map((t) => [t, 0, 0, ''])
const rows = filas(K.hunk, K.ctx, K.del, K.add, K.meta, K.add, K.ctx, K.pliegue, K.ctx, K.add, K.ctx, K.hunk, K.del)

test('cada tanda de quitadas y añadidas cuenta una vez', () => {
  assert.deepEqual(inicios(rows), [2, 9, 12])
  assert.deepEqual(inicios(filas(K.hunk, K.ctx)), [])
})

test('adelante y atrás desde cualquier fila', () => {
  assert.equal(salto(rows, -1, 1), 2)
  assert.equal(salto(rows, 2, 1), 9)
  assert.equal(salto(rows, 12, 1), -1)
  assert.equal(salto(rows, 12, -1), 9)
  assert.equal(salto(rows, 5, -1), 2) // a mitad de una tanda, atrás va a su principio
  assert.equal(salto(rows, 2, -1), -1)
})
