import test from 'node:test'
import assert from 'node:assert/strict'
import { SIGUE, sangria, sangrias, bloques, queda } from '../src/js/plegado.js'

const de = (codigo) => [...bloques(codigo.split('\n').map((l) => sangria(l)))]
const orden = (b) => b.sort((x, y) => x[0] - y[0])

test('el sangrado cuenta columnas y las líneas en blanco no tienen', () => {
  assert.equal(sangria('a'), 0)
  assert.equal(sangria('    a'), 4)
  assert.equal(sangria('\ta'), 4)
  assert.equal(sangria('  \ta'), 4) // el tabulador llega hasta la columna siguiente
  assert.equal(sangria(''), -1)
  assert.equal(sangria('   \r\n'), -1)
})

test('un bloque acaba antes de la llave que lo cierra y sin las líneas en blanco del final', () => {
  const codigo = ['func a() {', '\tif x {', '\t\ty()', '', '\t\tz()', '\t}', '}', '', 'var b = 1'].join('\n')
  assert.deepEqual(orden(de(codigo)), [[0, 5], [1, 4]])
})

test('por sangría: los bloques llegan hasta el final del archivo', () => {
  assert.deepEqual(orden(de('a:\n  b:\n    c\n\n')), [[0, 2], [1, 2]])
})

test('sin sangrado no hay nada que plegar', () => {
  assert.deepEqual(de('a\nb\n\nc'), [])
  assert.deepEqual(de(''), [])
})

const l = (texto, pintado = '', extra = {}) => ({ texto, pintado, arranca: false, comentario: false, ...extra })

test('queda: comillas y comentarios que siguen abiertos', () => {
  assert.equal(queda('`SELECT'), '`')
  assert.equal(queda('FROM x`', '`'), '')
  assert.equal(queda('"""Explica'), '"""')
  assert.equal(queda('"a\\"b"'), '')
  assert.equal(queda('/* uno'), '*/')
  assert.equal(queda("// no abre lo de l'apóstrofo"), '')
  assert.equal(queda("# tampoco l'otro"), '')
})

test('una cadena de varias líneas sin sangrar no corta el bloque que la contiene', () => {
  const lineas = [l('func a() {'), l('\tq := `SELECT', '`SELECT'), l('FROM x', 'FROM x', { arranca: true }), l('`', '`', { arranca: true }), l('\treturn q'), l('}')]
  assert.deepEqual(sangrias(lineas), [0, 4, SIGUE, SIGUE, 4, 0])
  assert.deepEqual(orden([...bloques(sangrias(lineas))]), [[0, 4], [1, 3]])
})

test('una racha de comentarios se pliega y las líneas sueltas coloreadas como texto no', () => {
  const c = { arranca: true, comentario: true }
  assert.deepEqual([...bloques(sangrias([l('// a', '// a', c), l('// b', '// b', c), l('// c', '// c', c), l('var x = 1')]))], [[0, 2]])
  const sueltas = [l('dist', 'dist', { arranca: true }), l('node_modules', 'node_modules', { arranca: true })]
  assert.deepEqual([...bloques(sangrias(sueltas))], [])
})

test('un archivo enorme o una línea sin fin no cuelgan la vista', () => {
  const antes = Date.now()
  const n = 100_000
  assert.equal(bloques(Array.from({ length: n }, (_, i) => i)).size, n - 1) // cada línea más honda que la anterior
  assert.equal(queda('"'.repeat(1_000_001)), '"""') // un número impar de triples
  assert.equal(queda('/*' + '<img onerror=x>'.repeat(100_000)), '*/')
  assert.ok(Date.now() - antes < 3000)
})
