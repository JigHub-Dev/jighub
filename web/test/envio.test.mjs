// Lo escrito no se pierde cuando un envío falla. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { PREFIJO, clave, explica, olvidaTodo, repetidos, sinPedirlo } from '../src/js/envio.js'

globalThis.document = { documentElement: { lang: 'es' } } // lo que se comprueba son los textos en español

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

test('un doble clic no manda dos veces lo mismo mientras el primero está en camino', () => {
  let campos = [['body', 'hola']]
  const freno = repetidos(() => campos)
  const form = { matches: () => true }
  const envia = () => {
    let frenado = false
    freno.envia({ target: form, preventDefault: () => (frenado = true), stopImmediatePropagation: () => {} })
    if (!frenado) freno.sale({ detail: { elt: form, requestConfig: { verb: 'post' } } })
    return !frenado
  }
  assert.equal(envia(), true)
  assert.equal(envia(), false, 'el segundo igual no sale')
  campos = [['body', 'otra cosa']]
  assert.equal(envia(), true, 'con otros datos sí')
  freno.vuelve({ detail: { elt: form } })
  assert.equal(envia(), true, 'ya contestado, se puede repetir a propósito')
})

test('un refresco que llega solo no avisa de su fallo a quien está escribiendo', () => {
  assert.ok(sinPedirlo({ verb: 'get', triggeringEvent: { type: 'jighub:vivo' } }))
  assert.ok(!sinPedirlo({ verb: 'get', triggeringEvent: { type: 'click' } }))
  assert.ok(!sinPedirlo(undefined))
  assert.ok(sinPedirlo({ verb: 'get', elt: { hasAttribute: (a) => a === 'data-sin-aviso' } }))
  assert.ok(!sinPedirlo({ verb: 'post', elt: { hasAttribute: () => false } }))
})
