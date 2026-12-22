// Atajos de web/src/js/issues.js: cada tecla pulsa o enfoca algo que la página pinta. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { atiende } from '../src/js/issues.js'

const hecho = []
const control = (nombre, mas = {}) => ({ click: () => hecho.push('pulsar ' + nombre), focus: () => hecho.push('foco ' + nombre), select: () => {}, ...mas })
const pagina = (tipo, dentro = {}) => {
  const raiz = { querySelector: (s) => dentro[s] || null }
  return { querySelector: (s) => (s === `[data-${tipo}]` ? raiz : dentro[s] || null), querySelectorAll: () => [], getElementById: (id) => dentro['#' + id] || null }
}
function tecla(key, doc, { encendidos = true, ...mas } = {}) {
  hecho.length = 0
  let frenado = false
  atiende({ key, preventDefault: () => (frenado = true), ...mas }, doc, () => encendidos)
  return { hecho: [...hecho], frenado }
}
const NUEVO = 'a[href$="/issues/nuevo"]'

test('no actúa escribiendo, con modificadores, apagados ni con la tecla pegada', () => {
  const doc = pagina('issues', { [NUEVO]: control('nuevo') })
  const campo = { closest: () => ({}) }
  for (const mas of [{ target: campo }, { target: { isContentEditable: true } }, { ctrlKey: true }, { metaKey: true }, { altKey: true }, { isComposing: true }, { repeat: true }, { encendidos: false }]) {
    assert.deepEqual(tecla('c', doc, mas), { hecho: [], frenado: false })
  }
  assert.deepEqual(tecla('c', doc), { hecho: ['pulsar nuevo'], frenado: true })
})

test('sin el enlace (sin permiso, o en /issues) c y n no hacen nada', () => {
  assert.deepEqual(tecla('c', pagina('issues')), { hecho: [], frenado: false })
  assert.deepEqual(tecla('n', pagina('issue')), { hecho: [], frenado: false })
})

test('en un issue: n abre otro, u vuelve a la lista y / abre la paleta', () => {
  const doc = pagina('issue', {
    '.pagina-acciones a[href$="/issues/nuevo"]': control('nuevo'),
    '.pagina-acciones a[href$="/issues"]': control('lista'),
    '[data-paleta]': control('paleta'),
  })
  assert.deepEqual(tecla('n', doc).hecho, ['pulsar nuevo'])
  assert.deepEqual(tecla('u', doc).hecho, ['pulsar lista'])
  assert.deepEqual(tecla('/', doc).hecho, ['pulsar paleta'])
})

test('l, a, m sin marcados abren la columna del filtro', () => {
  const menu = { open: false }
  const columna = { closest: () => menu, querySelector: () => control('primera') }
  const r = tecla('a', pagina('issues', { '[data-filtro="asignado"]': columna }))
  assert.equal(menu.open, true)
  assert.deepEqual(r, { hecho: ['foco primera'], frenado: true })
})

test('l con marcados elige la acción y enfoca la etiqueta, sin enviar', () => {
  const accion = { value: 'cerrar' }
  const valor = control('etiqueta', { dataset: { lote: 'etiquetar desetiquetar' } })
  const form = {
    querySelector: (s) => (s === 'select[name=accion]' ? accion : valor),
    querySelectorAll: () => [valor],
    requestSubmit: () => hecho.push('enviar'),
  }
  const r = tecla('l', pagina('issues', { 'input[name=n]:checked': {}, '.iss-lista': form }))
  assert.equal(accion.value, 'etiquetar')
  assert.equal(valor.hidden, false)
  assert.deepEqual(r.hecho, ['foco etiqueta'])
})
