// Lo escrito no se pierde cuando un envío falla. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { PREFIJO, clave, explica, olvidaTodo } from '../src/js/envio.js'

test('el motivo del servidor manda, y se dice que lo escrito sigue ahí', () => {
  const aviso = encodeURIComponent('La <b>conversación</b> está bloqueada.')
  assert.equal(explica({ estado: 400, aviso, escritura: true, escrito: true }), 'La <b>conversación</b> está bloqueada. Lo que escribiste sigue aquí.')
})

test('sin motivo se explica por el estado, y si no se sabe si se hizo se dice', () => {
  assert.match(explica({ estado: 401, escritura: true }), /sesión venció/)
  assert.match(explica({ estado: 403, escritura: true }), /permiso/)
  for (const estado of [0, 500, 503]) assert.match(explica({ estado, escritura: true }), /No sabemos si se hizo/)
  assert.doesNotMatch(explica({ estado: 503, escritura: false, escrito: true }), /No sabemos|sigue aquí/)
  assert.match(explica({ estado: 429, aviso: '%E0%A4%A', escritura: true }), /Demasiadas/)
})

test('los borradores van por cuenta y se borran todos al salir', () => {
  assert.notEqual(clave('/a/b/issues/1', 't', 'ana'), clave('/a/b/issues/1', 't', 'eva'))
  assert.equal(clave('/a/b/issues/1', 't', ''), null)
  const datos = new Map([[PREFIJO + 'x', '1'], ['jighub_tema', 'oscuro'], [PREFIJO + 'y', '2']])
  olvidaTodo({ get length() { return datos.size }, key: (i) => [...datos.keys()][i], removeItem: (k) => datos.delete(k) }, PREFIJO)
  assert.deepEqual([...datos.keys()], ['jighub_tema'])
})
