// La precarga de páginas. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { contesta, creaGuarda, destino, entreVentanas, usada } from '../src/js/precarga.js'

const aqui = new URL('https://jighub.test/equipo/jig')
const enlace = (href, atributos = {}, dentro = false) => ({
  target: atributos.target,
  getAttribute: (n) => (n === 'href' ? href : (atributos[n] ?? null)),
  hasAttribute: (n) => n in atributos,
  closest: () => (dentro ? {} : null),
})

test('solo se adelanta lo que hx-boost pediría', () => {
  assert.equal(destino(enlace('/equipo/jig/issues#c1'), aqui), 'https://jighub.test/equipo/jig/issues')
  for (const [a, por] of [
    [enlace('https://otro.test/x'), 'otro sitio'],
    [enlace('/equipo/jig#L3'), 'la misma página'],
    [enlace('/equipo/jig/crudo/@1/a.html'), 'archivo crudo'],
    [enlace('/equipo/jig/issues', { download: '' }), 'descarga'],
    [enlace('/equipo/jig/issues', { target: '_blank' }), 'otra pestaña'],
    [enlace('/equipo/jig/issues', { 'hx-get': '/x' }), 'petición propia'],
    [enlace('/equipo/jig/issues', {}, true), 'sin boost'],
    [null, 'sin enlace'],
  ]) assert.equal(destino(a, aqui), null, por)
})

test('una a la vez, se entrega una sola vez y caduca', async () => {
  let t = 0
  const pedidas = []
  let llega
  const g = creaGuarda((url) => (pedidas.push(url), new Promise((ok) => (llega = ok))), () => t)
  g.pide('/a')
  g.pide('/b') // con /a en camino no sale otra
  assert.deepEqual(pedidas, ['/a'])
  const p = g.toma('/a')
  llega('A')
  assert.equal(await p, 'A')
  assert.equal(g.toma('/a'), null)

  await new Promise((ok) => setImmediate(ok))
  g.pide('/b')
  t += 9000
  assert.equal(g.toma('/b'), null, 'pasados los segundos no vale')
})

test('tope por minuto', async () => {
  let t = 0
  let n = 0
  const g = creaGuarda(() => (n++, Promise.resolve(null)), () => t)
  for (let i = 0; i < 50; i++) {
    g.pide('/p' + i)
    await new Promise((ok) => setImmediate(ok))
  }
  assert.equal(n, 30)
  t += 61000
  g.pide('/otra')
  assert.equal(n, 31)
})

test('el XHR contesta con lo precargado', () => {
  let visto
  const xhr = { onload: () => (visto = [xhr.status, xhr.response, xhr.responseURL, xhr.getResponseHeader('content-type')]) }
  contesta(xhr, { texto: '<p>', url: 'https://jighub.test/a', cabeceras: new Headers({ 'Content-Type': 'text/html' }) })
  assert.deepEqual(visto, [200, '<p>', 'https://jighub.test/a', 'text/html'])
  assert.match(xhr.getAllResponseHeaders(), /content-type: text\/html/)
})

test('al usarla: se cuenta la visita y, solo si marca algo, un HEAD', async () => {
  const pedidos = []
  const contadas = []
  const pide = (url, o) => (pedidos.push([url, o.method, o.keepalive, o.headers['HX-Boosted']]), Promise.resolve())
  const avisa = (url, cuerpo) => contadas.push(String(cuerpo))
  await usada({ url: 'https://jighub.test/a', cabeceras: new Headers({ 'Jh-Al-Usar': '1', 'Jh-Visita': 'J' }) }, pide, avisa)
  await usada({ url: 'https://jighub.test/b', cabeceras: new Headers({ 'Jh-Visita': 'K' }) }, pide, avisa)
  await usada({ url: 'https://jighub.test/c', cabeceras: new Headers() }, pide, avisa)
  assert.deepEqual(pedidos, [['https://jighub.test/a', 'HEAD', true, 'true']])
  assert.deepEqual(contadas, ['v=J', 'v=K'])
})

test('un envío en una ventana tira lo precargado en las demás', () => {
  const canales = []
  const canal = () => {
    const c = { postMessage: () => canales.filter((x) => x !== c).forEach((x) => x.onmessage()) }
    canales.push(c)
    return c
  }
  const tiradas = [0, 0]
  const envia = entreVentanas(() => tiradas[0]++, canal())
  entreVentanas(() => tiradas[1]++, canal())
  envia()
  assert.deepEqual(tiradas, [1, 1])
})
