// Las teclas de escribir código en el editor. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { alternaComentario, coincidencias, columnaDeNumeros, inicioDeLinea, marcaDe, posicion, reemplazaTodo, saltoDeLinea, teclas, unidadDe } from '../src/islands/teclas.js'

test('la sangría es la del archivo y, si no se nota, la de su tipo', () => {
  assert.equal(unidadDe('a:\n  b:\n    c: 1\n  d: 2\n', 'x.yml'), '  ')
  assert.equal(unidadDe('function a() {\n\treturn 1\n}\n', 'a.js'), '\t')
  assert.equal(unidadDe('/*\n * nota\n */\nclass A {\n    x\n    y\n}\n', 'A.java'), '    ')
  assert.equal(unidadDe('cualquier cosa', 'main.go'), '\t')
  assert.equal(unidadDe('', 'Makefile'), '\t')
  assert.equal(unidadDe('', 'a.yaml'), '  ')
  assert.equal(unidadDe('', 'a.py'), '    ')
})

test('Intro conserva la sangría y la aumenta tras una llave o los dos puntos', () => {
  assert.equal(saltoDeLinea('sin sangría', 11, '  ', 'a.js'), null)
  assert.deepEqual(saltoDeLinea('  x = 1', 7, '  ', 'a.js'), { texto: '\n  ', cursor: 3 })
  assert.deepEqual(saltoDeLinea('if (a) {', 8, '  ', 'a.js'), { texto: '\n  ', cursor: 3 })
  assert.deepEqual(saltoDeLinea('  f() {}', 7, '  ', 'a.js'), { texto: '\n    \n  ', cursor: 5 })
  assert.deepEqual(saltoDeLinea('def f():', 8, '    ', 'a.py'), { texto: '\n    ', cursor: 5 })
  assert.equal(saltoDeLinea('nota:', 5, '  ', 'a.md'), null)
  assert.equal(saltoDeLinea('una (', 5, '  ', 'a.md'), null)
})

test('comentar y descomentar, según el archivo', () => {
  assert.deepEqual(marcaDe('a/b.go'), ['//'])
  assert.deepEqual(marcaDe('Dockerfile'), ['#'])
  assert.equal(marcaDe('a.json'), null)
  const codigo = ['  a()', '', '    b()']
  const comentado = alternaComentario(codigo, ['//'])
  assert.deepEqual(comentado, ['  // a()', '', '  //   b()'])
  assert.deepEqual(alternaComentario(comentado, ['//']), codigo)
  assert.deepEqual(alternaComentario(['<p>'], ['<!--', '-->']), ['<!-- <p> -->'])
  assert.deepEqual(alternaComentario(['<!-- <p> -->'], ['<!--', '-->']), ['<p>'])
})

test('buscar no interpreta expresiones y reemplazar escribe tal cual', () => {
  assert.deepEqual(coincidencias('a.b A.B axb', 'a.b', false), [0, 4])
  assert.deepEqual(coincidencias('a.b A.B', 'a.b', true), [0])
  assert.deepEqual(coincidencias('abc', '', false), [])
  assert.deepEqual(reemplazaTodo('x(1) x(1)', 'x(1)', '$& $1', false), { texto: '$& $1 $& $1', n: 2 })
  assert.deepEqual(reemplazaTodo('abc', '', 'z', false), { texto: 'abc', n: 0 })
})

test('línea y columna', () => {
  const t = 'uno\ndos\ntres'
  assert.deepEqual(posicion(t, 0), { linea: 1, col: 1 })
  assert.deepEqual(posicion(t, 4), { linea: 2, col: 1 })
  assert.deepEqual(posicion(t, 10), { linea: 3, col: 3 })
  assert.equal(inicioDeLinea(t, 3), 8)
  assert.equal(inicioDeLinea(t, 99), 8)
})

test('la columna de números tiene uno por línea', () => {
  assert.equal(columnaDeNumeros(''), '1')
  assert.equal(columnaDeNumeros('a\nb\n'), '1\n2\n3')
})

test('el Intro que confirma una composición (IME) no toca el texto', () => {
  let pulsa
  teclas({ value: '  x', selectionStart: 3, addEventListener: (t, f) => t === 'keydown' && (pulsa = f) }, () => 'a.js')
  for (const mas of [{ isComposing: true }, { keyCode: 229 }]) {
    let frenado = false
    pulsa({ key: 'Enter', preventDefault: () => (frenado = true), ...mas })
    assert.equal(frenado, false)
  }
})
