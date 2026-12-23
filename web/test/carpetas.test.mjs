// Lista de archivos en árbol. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { carpetaDe, porCarpetas, filasDeArbol, filaDeRuta, teclaArbol, revela, leeCarpetas, guardaCarpetas, leePlegadas, guardaPlegadas, MAX_PLEGADAS } from '../src/js/carpetas.js'

const files = ['a/x.go', 'README.md', 'b/c/y.go', 'a/z.go', 'a/b/w.go'].map((path) => ({ path }))
const todos = [0, 1, 2, 3, 4]
const corto = (filas) => filas.map((x) => `${'.'.repeat(x.nivel)}${x.fi === undefined ? x.nom : files[x.fi].path}`)

test('cada carpeta junta lo suyo, en el orden en que aparece', () => {
  assert.equal(carpetaDe('a/b/w.go'), 'a/b/')
  assert.equal(carpetaDe('README.md'), '')
  assert.deepEqual(porCarpetas(todos, files), [0, 3, 4, 1, 2])
  assert.deepEqual(porCarpetas([2, 3, 0], files), [2, 3, 0])
  assert.deepEqual(porCarpetas([], files), [])
})

test('árbol con su cuenta y las carpetas de un solo hijo juntas', () => {
  const filas = filasDeArbol(todos, files)
  assert.deepEqual(corto(filas), ['a/', '.a/x.go', '.a/z.go', '.b/', '..a/b/w.go', 'README.md', 'b/c/', '.b/c/y.go'])
  assert.deepEqual(filas.map((x) => x.padre), [-1, 0, 0, 0, 3, -1, -1, 6])
  assert.equal(filas[0].n, 3)
  assert.equal(filas[6].dir, 'b/c/')
})

test('una carpeta plegada esconde lo de dentro', () => {
  const filas = filasDeArbol(todos, files, new Set(['a/']))
  assert.deepEqual(corto(filas), ['a/', 'README.md', 'b/c/', '.b/c/y.go'])
  assert.equal(filas[0].abierta, false)
  assert.equal(filaDeRuta(filas, files, 'a/b/w.go'), 0)
  assert.equal(filaDeRuta(filas, files, 'README.md'), 1)
  assert.equal(filaDeRuta(filas, files, 'no/esta'), -1)
})

test('teclado: subir, bajar, plegar e ir a la carpeta de arriba', () => {
  const filas = filasDeArbol(todos, files)
  assert.deepEqual(teclaArbol(filas, -1, 'ArrowUp'), { ir: 0 })
  assert.deepEqual(teclaArbol(filas, 7, 'ArrowDown'), { ir: 7 })
  assert.deepEqual(teclaArbol(filas, 0, 'ArrowRight'), { ir: 1 })
  assert.deepEqual(teclaArbol(filas, 0, 'ArrowLeft'), { alterna: 'a/' })
  assert.deepEqual(teclaArbol(filas, 4, 'ArrowLeft'), { ir: 3 })
  assert.equal(teclaArbol(filas, 5, 'ArrowLeft'), null)
  assert.equal(teclaArbol(filas, 1, 'ArrowRight'), null)
  assert.deepEqual(teclaArbol(filas, 0, ' '), { alterna: 'a/' })
  assert.deepEqual(teclaArbol(filas, 1, 'Enter'), { abre: true })
  assert.deepEqual(teclaArbol(filasDeArbol(todos, files, new Set(['a/'])), 0, 'ArrowRight'), { alterna: 'a/' })
  assert.equal(teclaArbol([], -1, 'ArrowDown'), null)
})

test('revela abre solo lo que escondía la ruta', () => {
  const p = new Set(['a/', 'a/b/', 'b/c/'])
  assert.deepEqual([...revela(p, 'a/b/w.go')], ['b/c/'])
  assert.equal(revela(p, 'README.md'), p)
})

test('se recuerda en el navegador, por proyecto y con tope', () => {
  const m = new Map()
  const almacen = () => ({ getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, v), removeItem: (k) => m.delete(k) })
  assert.equal(leeCarpetas(almacen), false)
  guardaCarpetas(true, almacen)
  assert.equal(leeCarpetas(almacen), true)
  guardaPlegadas('/o/p', new Set(['a/']), almacen)
  assert.deepEqual([...leePlegadas('/o/p', almacen)], ['a/'])
  assert.equal(leePlegadas('/o/otro', almacen).size, 0)
  guardaPlegadas('/o/p', new Set(), almacen)
  assert.equal(m.has('jighub_diff_plegadas:/o/p'), false)
  guardaPlegadas('/o/p', new Set(Array.from({ length: MAX_PLEGADAS + 5 }, (_, i) => `d${i}/`)), almacen)
  assert.equal(leePlegadas('/o/p', almacen).size, MAX_PLEGADAS)
  const roto = () => { throw new Error('sin almacén') }
  assert.equal(leePlegadas('/o/p', roto).size, 0)
  guardaPlegadas('/o/p', new Set(['a/']), roto)
})
