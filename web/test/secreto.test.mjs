// El secreto de una sola vez queda a la vista y con el foco. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { muestraSecreto } from '../src/js/secreto.js'

test('sube hasta el secreto y enfoca su título una sola vez, sin tocar el valor', () => {
  const hecho = []
  const atributos = new Set()
  const titulo = { setAttribute: (k, v) => hecho.push(`${k}=${v}`), focus: () => hecho.push('foco') }
  const nota = {}
  const caja = {
    querySelector: (s) => ({ h2: titulo, '.flash p': nota })[s] ?? assert.fail(`no debe buscar ${s}`),
    setAttribute: (k) => atributos.add(k),
    scrollIntoView: () => hecho.push('sube'),
  }
  const doc = { querySelector: () => (atributos.has('data-secreto-visto') ? null : caja) }
  assert.equal(muestraSecreto(doc), true)
  assert.deepEqual(hecho, ['aria-describedby=secreto-nota', 'sube', 'foco'])
  assert.equal(nota.id, 'secreto-nota')
  assert.equal(titulo.tabIndex, -1)
  assert.equal(muestraSecreto(doc), false)
  assert.equal(hecho.length, 3)
})
