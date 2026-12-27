import { test } from 'node:test'
import assert from 'node:assert/strict'

const avisos = []
Object.assign(globalThis, {
  innerHeight: 800,
  IntersectionObserver: class { observe() {} unobserve() {} },
  CustomEvent: class { constructor(tipo, o) { Object.assign(this, { tipo, ...o }) } },
  document: { querySelectorAll: () => [], addEventListener() {}, dispatchEvent: (e) => avisos.push(e.tipo), activeElement: null },
})
const { pon } = await import('../src/js/tramos.js')

// Un tramo de juguete con cuatro trozos; el tercero (índice 2) está en pantalla.
const monta = () => {
  avisos.length = 0
  const orden = []
  const tramo = { isConnected: true, dataset: { tramo: '/a?tramo=1' } }
  tramo.children = [-9000, -2600, 100, 2500].map((top, i) => ({
    getBoundingClientRect: () => ({ top, bottom: top + 2400 }),
    querySelectorAll: () => [],
    querySelector: () => null,
    classList: { contains: () => false },
    contains: () => false,
    replaceWith: () => orden.push(i),
  }))
  const nuevo = { children: tramo.children.map(() => ({ querySelectorAll: () => [] })) }
  return { tramo, nuevo, orden }
}

test('un trozo por rato libre, de lo que se ve a lo lejano, y un solo aviso al final', async () => {
  const { tramo, nuevo, orden } = monta()
  const hechos = []
  await pon(tramo, nuevo, async () => hechos.push(orden.length))
  assert.deepEqual(orden, [2, 1, 3, 0])
  assert.deepEqual(hechos, [0, 1, 2, 3])
  assert.equal(tramo.dataset.tramo, undefined)
  assert.deepEqual(avisos, ['jh:tramo'])
})

test('si el tramo ya no está, o es de otro archivo, no se pinta lo que queda', async () => {
  for (const cambia of [(t) => (t.isConnected = false), (t) => (t.dataset.tramo = '/b?tramo=1')]) {
    const { tramo, nuevo, orden } = monta()
    let ratos = 0
    await pon(tramo, nuevo, async () => ratos++ && cambia(tramo))
    assert.deepEqual(orden, [2])
    assert.deepEqual(avisos, [])
  }
})
