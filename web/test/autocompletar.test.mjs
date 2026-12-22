// Cuándo se ofrecen sugerencias de @ y #. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { contexto, disparador } from '../src/js/autocompletar.js'

const en = (texto) => disparador(texto.replace('|', ''), texto.indexOf('|'))

test('una mención empieza tras un espacio o al principio, no dentro de una palabra ni de un correo', () => {
  assert.deepEqual(en('@an|'), { signo: '@', q: 'an', proyecto: '', desde: 0 })
  assert.deepEqual(en('hola (@|'), { signo: '@', q: '', proyecto: '', desde: 6 })
  for (const t of ['ana@ejem|', 'é@an|', 'a/@an|', '.@an|', '@an|a', '@12|']) assert.equal(en(t), null, t)
})

test('un equipo se escribe como organización/equipo', () => {
  assert.deepEqual(en('@acme/nu|'), { signo: '@', q: 'acme/nu', proyecto: '', desde: 0 })
  assert.deepEqual(en('hola @acme/|'), { signo: '@', q: 'acme/', proyecto: '', desde: 5 })
  assert.equal(en('@acme/nucleo/x|'), null)
})

test('una referencia admite el proyecto delante', () => {
  assert.deepEqual(en('ver #4|'), { signo: '#', q: '4', proyecto: '', desde: 4 })
  assert.deepEqual(en('ver otro#cai|'), { signo: '#', q: 'cai', proyecto: 'otro', desde: 4 })
  for (const t of ['## |', '##|', 'org/otro#1|', '# Título|', 'x_#1|']) assert.equal(en(t), null, t)
})

test('dentro de código no se ofrece nada', () => {
  assert.equal(en('`@an|'), null)
  assert.equal(en('```\n@an|'), null)
  assert.ok(en('```\nx\n```\n@an|'))
  assert.ok(en('`x` @an|'))
})

test('el proyecto y el sujeto salen de la dirección', () => {
  assert.deepEqual(contexto('/equipo/jig/issues/7'), { base: '/equipo/jig', de: 'issue', n: '7' })
  assert.deepEqual(contexto('/equipo/jig/issues/nuevo'), { base: '/equipo/jig', de: 'issue', n: '' })
  assert.deepEqual(contexto('/equipo/jig/cambio/12/archivos'), { base: '/equipo/jig', de: 'land', n: '12' })
  assert.equal(contexto('/ajustes/respuestas'), null)
  assert.equal(contexto('/fragmentos/abc'), null)
})
