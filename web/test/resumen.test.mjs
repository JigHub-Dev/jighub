// El resumen de revisión en el diff. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { urlResumen, lineaDef, filaDeLinea, nombreDef, urgencia, porUrgencia } from '../src/js/resumen.js'
import { filtrar, pideResumen } from '../src/js/filtrar.js'

test('qué diffs tienen resumen', () => {
  assert.equal(urlResumen('/e/p/diff-rango/@1..@2'), '/e/p/diff-rango/@1..@2/resumen.json')
  assert.equal(urlResumen('/e/p/diff-rango/v1@1..3'), '/e/p/diff-rango/v1@1..3/resumen.json')
  assert.equal(urlResumen('/e/p/diff-rango/@3..v1@3'), '/e/p/diff-rango/@3..v1@3/resumen.json')
  assert.equal(urlResumen('/e/p/diff-rango/v1@12..principal@3'), '/e/p/diff-rango/v1@12..principal@3/resumen.json')
  assert.equal(urlResumen('/e/p/diff-rango/@3..v1@3?ruta=a'), '')
  assert.equal(urlResumen('/e/p/comparar-con/diff.json?con=e%2Fo&en=4'), '/e/p/comparar-con/resumen.json?con=e%2Fo&en=4')
  assert.equal(urlResumen('/e/p/diff-rango/@1..@2?ruta=a'), '')
  assert.equal(urlResumen('/e/p/cambio/12/diff.json'), '/e/p/cambio/12/resumen.json')
  assert.equal(urlResumen('/e/p/propuestas/3/diff.json?v=2'), '/e/p/propuestas/3/resumen.json?v=2')
  assert.equal(urlResumen('/e/p/propuestas/3/diff.json?v=2&desde=1'), '/e/p/propuestas/3/resumen.json?v=2&desde=1')
  assert.equal(urlResumen(undefined), '')
})

test('a la línea de la definición, o a la primera que viene después', () => {
  const raw = [[K.hunk, 8, 8, ''], [K.ctx, 8, 8, 'a'], [K.del, 9, 0, 'b'], [K.add, 0, 9, 'B'], [K.add, 0, 10, 'C']]
  assert.equal(filaDeLinea(raw, 'n', 9), 3)
  assert.equal(filaDeLinea(raw, 'o', 9), 2)
  assert.equal(filaDeLinea(raw, 'n', 2), 1)
  assert.equal(filaDeLinea(raw, 'n', 40), -1)
  assert.equal(filaDeLinea(raw, 'n', 0), -1)
  assert.deepEqual(lineaDef({ what: 'removed', old_line: 9 }), ['o', 9])
  assert.deepEqual(lineaDef({ what: 'changed', line: 9, old_line: 7 }), ['n', 9])
  assert.equal(nombreDef({ scope: 'Server', name: 'Run' }), 'Server.Run')
})

test('riesgo: y dueño: filtran con lo que dice el resumen, y negados', () => {
  const f = { path: 'a.go', op: 'modify' }
  const dicho = { risks: ['no_tests'], owners: ['@acme/Motor', 'ana@example.test'] }
  assert.equal(filtrar('riesgo:sin-pruebas')(f, false, dicho), true)
  assert.equal(filtrar('riesgo:zona')(f, false, dicho), false)
  assert.equal(filtrar('riesgo:zona')(f), false)
  assert.equal(filtrar('-riesgo:generado')(f, false, dicho), true)
  assert.equal(filtrar('riesgo:')(f, false, { risks: ['zone'] }), true)
  assert.equal(filtrar('dueño:@acme/motor')(f, false, dicho), true)
  assert.equal(filtrar('dueno:ana')(f, false, dicho), true)
  assert.equal(filtrar('-dueño:motor')(f, false, dicho), false)
  assert.equal(filtrar('dueño:web')(f, false, dicho), false)
  assert.equal(pideResumen('ext:go -dueño:x'), true)
  assert.equal(pideResumen('ext:go'), false)
})

test('lo delicado primero; lo generado, al final; los empates no se mueven', () => {
  const d = (risks, ...what) => ({ risks, definitions: what.map((w) => ({ what: w })) })
  const files = ['a', 'b', 'c', 'd', 'e'].map((path) => ({ path }))
  const porRuta = new Map([['a', d([])], ['b', d(['generated'])], ['c', d(['no_tests'])], ['d', d(['zone'])], ['e', d([], 'removed', 'changed')]])
  assert.deepEqual(porUrgencia([0, 1, 2, 3, 4], files, { porRuta }), [3, 2, 4, 0, 1])
  assert.equal(urgencia(undefined), 0)
  assert.equal(urgencia(d(['generated', 'no_tests'])), 50)
})
