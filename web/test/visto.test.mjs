// Una sugerencia no cambia bajo quien la está leyendo. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { conservaVisto, cambiaSugerencia, alPintar } from '../src/js/visto.js'

const figura = (rev, dataset = { visto: '/e/p/sugerencia/c1#0', avisa: '' }) => ({
  dataset: { ...dataset },
  querySelector: () => ({ getAttribute: () => `/e/p/sugerencia/c1?rev=${rev}` }),
})

test('la sugerencia que cambió no se funde y queda marcada para ofrecer «Actualizar»', () => {
  const vista = figura(1)
  assert.equal(conservaVisto(vista, figura(2)), true)
  assert.equal(vista.dataset.cambio, '')
  assert.equal(conservaVisto(vista, figura(1)), true, 'volvió a ser la misma')
  assert.equal(vista.dataset.cambio, undefined)
})

test('lo que ya no se puede aplicar se repinta, y lo demás con data-visto se conserva sin aviso', () => {
  assert.equal(conservaVisto(figura(1), figura(2, {})), false)
  const unir = figura(1, { visto: '/e/p/propuestas/1#1' })
  assert.equal(conservaVisto(unir, figura(2, { visto: '/e/p/propuestas/1#1' })), true)
  assert.equal(unir.dataset.cambio, undefined)
})

test('«Unir» se repinta si el título cambió: data-visto lo lleva', () => {
  const unir = (titulo) => figura(1, { visto: `/e/p/propuestas/1#1#${titulo}` })
  assert.equal(conservaVisto(unir('Arreglo'), unir('Otro')), false)
  assert.equal(conservaVisto(unir('Arreglo'), unir('Arreglo')), true)
})

test('en la isla del diff: cambia si las dos se pueden aplicar y la revisión es otra', () => {
  const html = (rev) => `<form class="sugerencia-aplicar" action="/e/p/sugerencia/c1?rev=${rev}"></form>`
  assert.equal(cambiaSugerencia(html(1), html(2)), true)
  assert.equal(cambiaSugerencia(html(1), '<p>otra prosa</p>' + html(1)), false)
  assert.equal(cambiaSugerencia(html(1), '<p>ya no se puede aplicar</p>'), false)
})

test('una isla que ya no está en la página no anota la versión como vista', () => {
  const oyentes = new Set()
  const doc = { visibilityState: 'hidden', addEventListener: (_, f) => oyentes.add(f), removeEventListener: (_, f) => oyentes.delete(f) }
  const vuelve = () => {
    doc.visibilityState = 'visible'
    for (const f of [...oyentes]) f()
  }
  let anotadas = 0
  const el = { isConnected: true }
  alPintar(el, doc, () => anotadas++)
  assert.equal(anotadas, 0, 'con la pestaña oculta espera')
  el.isConnected = false // se navegó a otra página
  vuelve()
  assert.equal(anotadas, 0)
  assert.equal(oyentes.size, 0)
  alPintar({ isConnected: true }, doc, () => anotadas++)
  assert.equal(anotadas, 1)
})
