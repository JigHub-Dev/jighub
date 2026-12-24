// Un refresco en vivo no toca lo que la persona tiene a medias. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'

globalThis.document = { addEventListener: () => {}, getElementById: () => null, activeElement: null }
const { ocupado, repone } = await import('../src/js/vivo.js')

const region = (campos, abierto = false) => ({
  contains: () => false,
  querySelectorAll: () => campos,
  querySelector: () => (abierto ? {} : null),
})
const campo = (c) => ({ closest: () => null, ...c })
const tocado = () => true
const sinTocar = () => false

test('una opción, una casilla, un texto o un desplegable cambiados y sin guardar cuentan como a medias', () => {
  const radio = campo({ type: 'radio', checked: false, defaultChecked: false })
  const casilla = campo({ type: 'checkbox', checked: true, defaultChecked: true })
  const texto = campo({ type: 'text', value: 'a', defaultValue: 'a' })
  const lista = campo({ type: 'select-one', options: [{ defaultSelected: false }, { defaultSelected: false }], selectedIndex: 0 })
  const todos = region([radio, casilla, texto, lista])
  assert.equal(ocupado(todos, tocado), false)
  for (const [c, cambia, deshace] of [
    [radio, { checked: true }, { checked: false }],
    [casilla, { checked: false }, { checked: true }],
    [texto, { value: '' }, { value: 'a' }],
    [lista, { selectedIndex: 1 }, { selectedIndex: 0 }],
  ]) {
    Object.assign(c, cambia)
    assert.equal(ocupado(todos, tocado), true, c.type)
    assert.equal(ocupado(todos, sinTocar), false, 'lo que puso un script no cuenta: ' + c.type)
    Object.assign(c, deshace)
    assert.equal(ocupado(todos, tocado), false, 'deshecho: ' + c.type)
  }
})

test('un borrador repuesto y lo que está abierto también se respetan', () => {
  const borrador = campo({ type: 'textarea', value: 'hola', defaultValue: '' })
  assert.equal(ocupado(region([borrador]), sinTocar), true)
  assert.equal(ocupado(region([], true), sinTocar), true)
})

test('tras «Actualizar», un texto de conversación se queda con la base nueva y lo avisa; el resto, con la suya', () => {
  for (const conversacion of [true, false]) {
    const base = { value: '5' }
    const c = { type: 'textarea', value: 'lo de ahora', matches: () => conversacion, form: { querySelector: () => base } }
    const avisados = []
    repone(c, { v: 'lo mío', base: '4' }, (t) => avisados.push(t))
    assert.equal(c.value, 'lo mío')
    assert.equal(base.value, conversacion ? '5' : '4')
    assert.deepEqual(avisados, conversacion ? [c] : [])
  }
})
