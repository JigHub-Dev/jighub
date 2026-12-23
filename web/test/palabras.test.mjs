// Palabras que cambiaron dentro de una línea. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { cambios, porFila, parte, LARGO } from '../src/js/palabras.js'

const dice = (t, rangos) => rangos.map(([a, b]) => t.slice(a, b))

test('solo se marca lo que cambió, y las palabras seguidas van juntas', () => {
  const a = 'func total(items []Item) int {', b = 'func total(items []Item, tax float64) int {'
  const [x, y] = cambios(a, b)
  assert.deepEqual(x, [])
  assert.deepEqual(dice(b, y), [', tax float64'])
  const [q, w] = cambios('return uno dos', 'return tres cuatro')
  assert.deepEqual([dice('return uno dos', q), dice('return tres cuatro', w)], [['uno dos'], ['tres cuatro']])
})

test('dos líneas que no se parecen, o iguales, o enormes, van sin marcas', () => {
  assert.equal(cambios('import "os"', 'for _, x := range y {'), null)
  assert.equal(cambios('a = 1', 'a = 1'), null)
  assert.equal(cambios('a'.repeat(LARGO + 1), 'b'), null)
})

test('cada quitada con la añadida de su puesto, dentro de su bloque', () => {
  const f = (t, s) => [t, 0, 0, s]
  const raw = [f(K.del, 'a = 1'), f(K.del, 'b = 2'), f(K.add, 'a = 10'), f(K.meta, ''), f(K.ctx, 'x'), f(K.add, 'b = 3')]
  const de = porFila(raw)
  assert.deepEqual(dice('a = 1', de(raw[0])), ['1'])
  assert.deepEqual(dice('a = 10', de(raw[2])), ['10'])
  assert.equal(de(raw[1]), null)
  assert.equal(de(raw[5]), null)
})

test('los trozos de color se parten sin perder texto', () => {
  const partes = [['func ', 'k'], ['total', 'nf'], ['(x)', '']]
  const out = parte(partes, [[2, 7], [11, 12]])
  assert.equal(out.map((p) => p[0]).join(''), 'func total(x)')
  assert.deepEqual(out, [['fu', 'k'], ['nc ', 'k+'], ['to', 'nf+'], ['tal', 'nf'], ['(', ''], ['x', '+'], [')', '']])
})
