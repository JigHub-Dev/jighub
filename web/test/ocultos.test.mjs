import { test } from 'node:test'
import assert from 'node:assert/strict'
import { parteOcultos, hayOcultos } from '../src/js/ocultos.js'

const codigos = (txt) => parteOcultos(txt).filter(([, c]) => c).map(([, c]) => c)

test('el texto corriente sale entero', () => {
  const familia = '\u{1F468}\u200D\u{1F469}'
  const persa = '\u0645\u06CC\u200C\u062E'
  const bandera = '\u{1F3F4}\u{E0067}\u{E0062}\u{E007F}'
  for (const t of ['', 'func a() {', '\ta\u00F1\u00F3 \u20AC', familia, persa, bandera, '\u845B\u{E0100}', '\uFEFFprimera']) {
    assert.deepEqual(parteOcultos(t), [[t, '']])
  }
})

test('marca los que no se ven y no pierde texto', () => {
  const t = 'if x != "\u202E \u2066" { ad\u200Bmin \u{E0069}'
  assert.deepEqual(codigos(t), ['U+202E', 'U+2066', 'U+200B', 'U+E0069'])
  assert.equal(parteOcultos(t).map(([s]) => s).join(''), t)
  assert.deepEqual(codigos('us\u200Der a\uFEFF b\u001B'), ['U+200D', 'U+FEFF', 'U+001B'])
})

test('hayOcultos mira las líneas del diff', () => {
  assert.equal(hayOcultos('@@ -1 +1 @@\n-a\n+b'), false)
  assert.equal(hayOcultos('@@ -1 +1 @@\n+a\u200B'), true)
  assert.equal(hayOcultos(''), false)
})
