// htmx solo pinta páginas de jighub. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { soloPaginas } from '../src/js/paginas.js'

const origen = 'https://jighub.test'
let abierto
globalThis.location = { href: origen + '/atacante/p/issues/1', assign: (u) => (abierto = u) }

function llega({ tipo, cuerpo = '<div hx-post="/ajustes/tokens" hx-trigger="load">', estado = 200, verbo = 'get', ruta = '/atacante/p/crudo/x.txt', fin = origen + ruta, pinta = true }) {
  abierto = undefined
  const detail = {
    shouldSwap: pinta,
    isError: false,
    xhr: { status: estado, response: cuerpo, responseURL: fin, getResponseHeader: () => tipo },
    requestConfig: { verb: verbo },
    pathInfo: { finalRequestPath: ruta },
  }
  soloPaginas({ detail })
  return detail
}

test('un texto, un SVG o una descarga no se pintan: se abren con navegación normal', () => {
  for (const tipo of ['text/plain; charset=utf-8', 'image/svg+xml', 'application/octet-stream', 'application/json', 'text/htmlx', null]) {
    const d = llega({ tipo })
    assert.equal(d.shouldSwap, false, String(tipo))
    assert.equal(abierto, origen + '/atacante/p/crudo/x.txt', String(tipo))
  }
})

test('una página, un 204 o una respuesta vacía sin tipo se tratan como siempre', () => {
  for (const caso of [{ tipo: 'text/html; charset=utf-8' }, { tipo: 'TEXT/HTML' }, { tipo: null, estado: 204, cuerpo: '' }, { tipo: null, cuerpo: '' }]) {
    assert.equal(llega(caso).shouldSwap, true, JSON.stringify(caso))
    assert.equal(abierto, undefined)
  }
})

test('una escritura fallida no se convierte en otra cosa; una que acabó redirigida se abre', () => {
  let d = llega({ tipo: 'text/plain', estado: 422, verbo: 'post', ruta: '/o/tableros/1/valor' })
  assert.deepEqual([d.shouldSwap, d.isError, abierto], [false, true, undefined])
  d = llega({ tipo: 'text/plain', verbo: 'post', ruta: '/o/p/formulario' })
  assert.deepEqual([d.shouldSwap, d.isError, abierto], [false, true, undefined])
  d = llega({ tipo: 'text/plain', verbo: 'post', ruta: '/o/p/formulario', fin: origen + '/o/p/crudo/x.txt' })
  assert.deepEqual([d.shouldSwap, abierto], [false, origen + '/o/p/crudo/x.txt'])
})

test('lo que htmx ya no iba a pintar (un 4xx o 5xx) no navega a ningún sitio', () => {
  llega({ tipo: 'text/plain', estado: 404, pinta: false })
  assert.equal(abierto, undefined)
})

// El crudo de un @N es immutable un año e /img vale un día: el navegador puede dar su copia sin preguntar al servidor (y las
// guardadas antes de este arreglo no llevan Vary). El cliente decide por el tipo de la respuesta, venga de red o de caché.
test('una copia en caché de un texto o de un SVG tampoco se pinta', () => {
  for (const [tipo, ruta] of [['text/plain; charset=utf-8', '/atacante/p/crudo/@3/x.txt'], ['image/svg+xml', '/img?u=https%3A%2F%2Fmalo.test%2Fa.svg&s=f']]) {
    const d = llega({ tipo, ruta, cuerpo: '<svg><foreignObject><div hx-post="/ajustes/tokens" hx-trigger="load">' })
    assert.equal(d.shouldSwap, false, tipo)
    assert.equal(abierto, origen + ruta, tipo)
  }
})
