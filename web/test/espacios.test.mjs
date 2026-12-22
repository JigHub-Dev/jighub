// Ocultar lo que solo cambió en espacios. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { sinEspacios, leeOcultar, guardaOcultar } from '../src/js/espacios.js'

const del = (o, t) => [K.del, o, 0, t, o]
const add = (n, t) => [K.add, 0, n, t, 100 + n]

test('una línea que solo cambió de sangría sale como sin cambios, con el número de cada lado y el texto nuevo', () => {
  const { raw, ocultas } = sinEspacios([del(3, 'x = 1'), add(4, '    x = 1')])
  assert.deepEqual(raw, [[K.ctx, 3, 4, '    x = 1', 104]])
  assert.equal(ocultas, 1)
})

test('lo que cambió de verdad se queda, y en su sitio', () => {
  const { raw, ocultas } = sinEspacios([del(1, 'a'), del(2, 'b'), del(3, 'c'), add(1, 'nueva'), add(2, ' b'), add(3, 'C')])
  assert.deepEqual(raw.map((r) => [r[0], r[1], r[2]]), [
    [K.del, 1, 0], [K.add, 0, 1], [K.ctx, 2, 2], [K.del, 3, 0], [K.add, 0, 3],
  ])
  assert.equal(ocultas, 1)
})

test('quitar el salto de línea final no es un cambio, y su aviso se va con la pareja', () => {
  const aviso = [K.meta, 0, 0, 'Sin salto de línea al final del archivo']
  assert.deepEqual(sinEspacios([del(1, 'a'), add(1, 'a'), aviso]).raw, [[K.ctx, 1, 1, 'a', 101]])
  assert.deepEqual(sinEspacios([del(1, 'a'), add(1, 'b'), aviso]).raw, [del(1, 'a'), add(1, 'b'), aviso])
})

test('no empareja entre bloques distintos ni líneas cortadas', () => {
  const ctx = [K.ctx, 2, 1, 'sigue', 9]
  assert.equal(sinEspacios([del(1, 'a'), ctx, add(2, 'a')]).ocultas, 0)
  assert.equal(sinEspacios([del(1, 'abcd…'), add(1, 'abcd…')], 4).ocultas, 0)
})

test('la elección se recuerda, y sin almacén se ven', () => {
  const m = new Map()
  const almacen = () => ({ getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, v) })
  assert.equal(leeOcultar(almacen), false)
  guardaOcultar(true, almacen)
  assert.equal(leeOcultar(almacen), true)
  const roto = () => { throw new Error('bloqueado') }
  assert.equal(leeOcultar(roto), false)
  guardaOcultar(true, roto)
})
