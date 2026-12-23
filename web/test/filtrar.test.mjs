// Filtro de la lista de archivos del diff. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { filtrar } from '../src/js/filtrar.js'

const files = [
  { path: 'internal/web/Server.go', op: 'modify' },
  { path: 'internal/web/server_test.go', op: 'add' },
  { path: 'web/src/islands/diff.jsx', op: 'rename' },
  { path: 'package-lock.json', op: 'modify', generated: true },
  { path: 'docs/mi-es-nota.md', op: 'delete' },
]
const da = (q, vistos = []) => files.filter((f) => filtrar(q)(f, vistos.includes(f.path))).map((f) => f.path.split('/').pop())

test('texto de la ruta sin mayúsculas; un guion en un nombre sigue siendo texto', () => {
  assert.deepEqual(da('web/ server'), ['Server.go', 'server_test.go'])
  assert.deepEqual(da('mi-es'), ['mi-es-nota.md'])
  assert.deepEqual(da('-nota'), ['mi-es-nota.md'])
  assert.equal(da('').length, 5)
})

test('por extensión, por estado y negado', () => {
  assert.deepEqual(da('ext:go'), ['Server.go', 'server_test.go'])
  assert.deepEqual(da('*.go -es:prueba'), ['Server.go'])
  assert.deepEqual(da('-ext:go -es:generado'), ['diff.jsx', 'mi-es-nota.md'])
  assert.deepEqual(da('es:nuevo'), ['server_test.go'])
  assert.deepEqual(da('es:renombrado'), ['diff.jsx'])
  assert.deepEqual(da('-internal/ -web/'), ['package-lock.json', 'mi-es-nota.md'])
})

test('visto y sin ver; a medio escribir no vacía la lista', () => {
  assert.deepEqual(da('es:visto', ['package-lock.json']), ['package-lock.json'])
  assert.equal(da('es:sin-ver', ['package-lock.json']).length, 4)
  assert.equal(da('es:').length, 5)
  assert.deepEqual(da('es:gene'), ['package-lock.json'])
  assert.deepEqual(da('es:nada'), [])
})
