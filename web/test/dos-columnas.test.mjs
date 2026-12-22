// Qué línea va frente a cuál en el diff de dos columnas. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K, empareja, enColumna, admiteDos, leeModo, guardaModo } from '../src/js/dos-columnas.js'

const filas = (...tipos) => tipos.map((t) => [K[t]])

test('las quitadas y las añadidas de un bloque van frente a frente y lo que sobra deja hueco', () => {
  const { pares, de } = empareja(filas('hunk', 'ctx', 'del', 'del', 'del', 'add', 'ctx'))
  assert.deepEqual(pares, [[0, 0], [1, 1], [2, 5], [3, -1], [4, -1], [6, 6]])
  assert.deepEqual(de, [0, 1, 2, 3, 4, 2, 5])
})

test('un bloque que solo añade deja hueco a la izquierda', () => {
  assert.deepEqual(empareja(filas('ctx', 'add', 'add')).pares, [[0, 0], [-1, 1], [-1, 2]])
})

test('dos tandas seguidas no se cruzan', () => {
  assert.deepEqual(empareja(filas('del', 'add', 'del', 'add')).pares, [[0, 1], [2, 3]])
  assert.deepEqual(empareja(filas('add', 'del')).pares, [[-1, 0], [1, -1]])
})

test('un pliegue o un tramo cortan el bloque y ocupan las dos columnas', () => {
  assert.deepEqual(empareja(filas('del', 'pliegue', 'add', 'hunk', 'add')).pares, [[0, -1], [1, 1], [-1, 2], [3, 3], [-1, 4]])
})

test('el aviso de «sin salto de línea» se queda en la columna de su línea', () => {
  assert.deepEqual(empareja(filas('del', 'meta', 'add', 'meta')).pares, [[0, 2], [1, 3]])
  assert.deepEqual(empareja(filas('del', 'add', 'meta')).pares, [[0, 1], [-1, 2]])
  assert.deepEqual(empareja(filas('ctx', 'meta')).pares, [[0, 0], [1, 1]])
})

test('toda fila sale en alguna columna de la fila visual que dice `de`', () => {
  const rows = filas('hunk', 'del', 'add', 'add', 'meta', 'ctx', 'del', 'meta', 'pliegue', 'add')
  const { pares, de } = empareja(rows)
  rows.forEach((_, i) => assert.ok(pares[de[i]].includes(i), `fila ${i}`))
  assert.deepEqual(empareja([]), { pares: [], de: [] })
})

test('en un hueco vale la otra columna', () => {
  assert.equal(enColumna([3, 7], 'o'), 3)
  assert.equal(enColumna([3, 7], 'n'), 7)
  assert.equal(enColumna([-1, 7], 'o'), 7)
  assert.equal(enColumna([3, -1], 'n'), 3)
})

test('un archivo añadido o eliminado se ve unificado', () => {
  assert.equal(admiteDos({ op: 'add' }), false)
  assert.equal(admiteDos({ op: 'delete' }), false)
  assert.equal(admiteDos({ op: 'modify' }), true)
  assert.equal(admiteDos({ op: 'rename' }), true)
})

test('el diseño se recuerda, y sin almacén no falla', () => {
  const datos = new Map()
  const almacen = () => ({ getItem: (k) => datos.get(k) ?? null, setItem: (k, v) => datos.set(k, v) })
  assert.equal(leeModo(almacen), 'uni')
  guardaModo('dos', almacen)
  assert.equal(leeModo(almacen), 'dos')
  const roto = () => {
    throw new Error('SecurityError')
  }
  assert.equal(leeModo(roto), 'uni')
  assert.doesNotThrow(() => guardaModo('dos', roto))
})
