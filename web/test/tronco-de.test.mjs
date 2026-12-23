import test from 'node:test'
import assert from 'node:assert/strict'
import { troncoDe } from '../src/js/tronco-de.js'

test('el tronco sale de la dirección de Código, de ?tronco= y de ?hasta=', () => {
  assert.equal(troncoDe('/o/p/arbol/v1@tip', '', '/o/p'), 'v1')
  assert.equal(troncoDe('/o/p/archivo/rel~2@14/a/b.go', '', '/o/p'), 'rel/2')
  assert.equal(troncoDe('/o/p/tronco', '?tronco=v1', '/o/p'), 'v1')
  assert.equal(troncoDe('/o/p/historia/a.go', '?hasta=v1%409', '/o/p'), 'v1')
})

test('principal, una carpeta con @ más abajo y otro proyecto no son un tronco', () => {
  assert.equal(troncoDe('/o/p/arbol/@12/src', '', '/o/p'), '')
  assert.equal(troncoDe('/o/p/arbol/src/algo@12', '', '/o/p'), '')
  assert.equal(troncoDe('/o/q/arbol/v1@tip', '', '/o/p'), '')
  assert.equal(troncoDe('/o/p/tronco', '?tronco=principal', '/o/p'), '')
})
