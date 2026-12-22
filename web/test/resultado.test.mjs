// Un resultado nuevo quita el anterior. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { retiraResultado } from '../src/js/resultado.js'

test('quita el aviso del resultado anterior y los emergentes, y nada más', () => {
  const quitados = []
  let pedido = ''
  retiraResultado({ querySelectorAll: (s) => ((pedido = s), [{ remove: () => quitados.push(1) }, { remove: () => quitados.push(2) }]) })
  assert.equal(pedido, '[data-resultado], #toasts > *')
  assert.deepEqual(quitados, [1, 2])
})
