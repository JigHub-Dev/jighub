// La copia de «Varios archivos» que vive en el navegador. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { TOPE, guardaBorrador, leeBorrador, operacion } from '../src/islands/varios.js'

globalThis.document = { documentElement: { lang: 'es' } } // lo que se comprueba son los textos en español

const almacen = (inicial) => {
  const m = new Map(Object.entries(inicial || {}))
  return { m, getItem: (k) => m.get(k) ?? null, setItem: (k, v) => void m.set(k, v), removeItem: (k) => void m.delete(k) }
}
const vacio = { motivo: '', notas: '', cambios: [] }

test('una copia rota o ajena no deja la pantalla sin arrancar', () => {
  for (const v of ['{', 'null', '7', '"x"', '[]', '{"hasta": 1e15}', '{"hasta": 1e15, "cambios": {}}']) assert.deepEqual(leeBorrador(almacen({ k: v }), 'k'), vacio, v)
  const bien = { orig: '', ruta: '<img src=x onerror=alert(1)>', texto: '', borrar: false }
  const borrado = { orig: 'a.go', ruta: 'a.go', texto: '', borrar: true }
  const cambios = [null, 1, 'x', {}, { ruta: 7, texto: '' }, { ruta: 'a' }, { ruta: 'a', borrar: true }, bien, borrado]
  const d = leeBorrador(almacen({ k: JSON.stringify({ hasta: 1e15, motivo: { toString: 1 }, notas: 'n', cambios }) }), 'k')
  assert.deepEqual(d, { motivo: '', notas: 'n', cambios: [bien, borrado] })
  assert.deepEqual(d.cambios.map(operacion), ['Nuevo', 'Se elimina'])
  const sinPermiso = { getItem: () => { throw new Error('bloqueado') } }
  assert.deepEqual(leeBorrador(sinPermiso, 'k'), vacio)
})

test('lo que no cabe no pisa la copia anterior, y lo caducado se borra', () => {
  const a = almacen()
  const uno = { motivo: 'm', notas: '', cambios: [] }
  assert.equal(guardaBorrador(a, 'k', uno, 1000), true)
  assert.equal(guardaBorrador(a, 'k', { ...uno, notas: 'x'.repeat(TOPE) }, 1000), false)
  assert.equal(leeBorrador(a, 'k', 1000).motivo, 'm')
  assert.deepEqual(leeBorrador(a, 'k', 1000 + 8 * 864e5), vacio)
  assert.equal(a.m.has('k'), false)
  assert.equal(guardaBorrador(a, 'k', vacio), true)
})
