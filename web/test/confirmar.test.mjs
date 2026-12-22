// Los botones con hx-confirm preguntan antes de enviar su formulario. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { confirmaEnvio } from '../src/js/confirmar.js'

function envio(atributos) {
  const e = {
    parado: false,
    enviado: true,
    submitter: atributos && {
      getAttribute: (a) => atributos[a] ?? null,
      matches: (sel) => sel.split(',').some((s) => s.slice(1, -1) in atributos),
    },
    preventDefault: () => (e.enviado = false),
    stopImmediatePropagation: () => (e.parado = true),
  }
  return e
}

test('si se dice que no, el formulario no se envía ni lo ve htmx', () => {
  const vistas = []
  const e = envio({ 'hx-confirm': '¿Borrar?' })
  confirmaEnvio(e, (t) => (vistas.push(t), false))
  assert.deepEqual(vistas, ['¿Borrar?'])
  assert.equal(e.enviado, false)
  assert.equal(e.parado, true)
})

test('si se dice que sí, sigue su camino', () => {
  const e = envio({ 'hx-confirm': '¿Borrar?' })
  confirmaEnvio(e, () => true)
  assert.equal(e.enviado, true)
  assert.equal(e.parado, false)
})

test('sin pregunta, sin botón o con petición propia (la pregunta htmx) no se pregunta', () => {
  for (const e of [envio({}), envio(null), envio({ 'hx-confirm': '¿Borrar?', 'hx-post': '/x' })]) {
    confirmaEnvio(e, () => assert.fail('no debía preguntar'))
    assert.equal(e.enviado, true)
  }
})
