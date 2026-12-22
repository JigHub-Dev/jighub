// Atajos de markdown y continuación de listas. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { envuelve, intro, enCodigo } from '../src/js/escribir.js'

// aplica hace el cambio que devuelven y marca la selección con «|».
const aplica = (texto, [desde, hasta, por, a, b]) => {
  const t = texto.slice(0, desde) + por + texto.slice(hasta)
  return a === b ? t.slice(0, a) + '|' + t.slice(a) : t.slice(0, a) + '|' + t.slice(a, b) + '|' + t.slice(b)
}
const enter = (conCursor) => {
  const pos = conCursor.indexOf('|')
  const texto = conCursor.replace('|', '')
  const paso = intro(texto, pos)
  return paso && aplica(texto, paso)
}

test('poner y quitar la negrita', () => {
  assert.equal(aplica('hola mundo', envuelve('hola mundo', 5, 10, '**')), 'hola **|mundo|**')
  assert.equal(aplica('hola **mundo**', envuelve('hola **mundo**', 7, 12, '**')), 'hola |mundo|')
  assert.equal(aplica('hola **mundo**', envuelve('hola **mundo**', 5, 14, '**')), 'hola |mundo|')
  assert.equal(aplica('a b', envuelve('a b', 1, 3, '_')), 'a _|b|_')
})

test('Intro continúa listas, tareas y citas, y un elemento vacío las cierra', () => {
  assert.equal(enter('- uno|'), '- uno\n- |')
  assert.equal(enter('  9. nueve|'), '  9. nueve\n  10. |')
  assert.equal(enter('- [x] hecho|'), '- [x] hecho\n- [ ] |')
  assert.equal(enter('> cita|'), '> cita\n> |')
  assert.equal(enter('> - a|'), '> - a\n> - |')
  assert.equal(enter('- uno\n- |'), '- uno\n|')
  assert.equal(enter('> |'), '|')
})

test('fuera de una lista o dentro de código no hace nada', () => {
  for (const t of ['hola|', '**negrita**|', '|- uno', '```\n- uno|', 'un `- |`']) assert.equal(enter(t), null, t)
  assert.equal(enCodigo('a `b', 4), true)
  assert.equal(enCodigo('a `b` c', 7), false)
})
