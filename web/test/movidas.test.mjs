// Código movido dentro de un archivo. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { movidas } from '../src/js/movidas.js'

const del = (s) => [K.del, 1, 0, s]
const add = (s) => [K.add, 0, 1, s]
const ctx = (s) => [K.ctx, 1, 1, s]
const cuerpo = ['func total(items []Item) int {', 'for _, it := range items {', 'sum += it.Price', '}']

test('un tramo que se quita aquí y aparece allí, aunque cambie la sangría', () => {
  const raw = [...cuerpo.map(del), ctx('otra cosa'), ...cuerpo.map((s) => add('\t' + s)), add('nueva')]
  const m = movidas(raw)
  assert.equal(m.size, 8)
  assert.equal(m.has(raw[0]), true)
  assert.equal(m.has(raw[raw.length - 1]), false)
})

test('resangrar en su sitio, dos líneas sueltas o solo llaves no cuentan', () => {
  assert.equal(movidas([...cuerpo.map(del), ...cuerpo.map((s) => add('  ' + s))]).size, 0)
  assert.equal(movidas([del(cuerpo[0]), del(cuerpo[1]), ctx('x'), add(cuerpo[0]), add(cuerpo[1])]).size, 0)
  assert.equal(movidas([del('}'), del('}'), del('}'), ctx('x'), add('}'), add('}'), add('}')]).size, 0)
})
