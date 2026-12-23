// El service worker de los avisos, sin navegador: se evalúa con un «self» de mentira. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import vm from 'node:vm'

const pwa = new URL('../../internal/web/pwa/', import.meta.url)
const codigo = fs.readFileSync(new URL('sw.js', pwa), 'utf8')
const origen = 'https://jighub.test'

function carga(ventanas = [], suscripcion = null) {
  const oyentes = {}
  const avisos = []
  const abiertas = []
  const peticiones = []
  const self = {
    location: { origin: origen },
    navigator: { userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)' },
    addEventListener: (tipo, f) => (oyentes[tipo] = f),
    registration: { showNotification: async (t, o) => avisos.push([t, o]), pushManager: { getSubscription: async () => suscripcion } },
    clients: { matchAll: async () => ventanas, openWindow: async (u) => abiertas.push(u) },
  }
  const fetch = async (ruta, o) => (peticiones.push([ruta, o]), { ok: true })
  vm.runInNewContext(codigo, { self, fetch, URL, Intl, btoa, atob, Uint8Array })
  const dispara = async (tipo, evento) => {
    let espera
    oyentes[tipo]({ ...evento, waitUntil: (p) => (espera = p) })
    await espera
  }
  return { oyentes, avisos, abiertas, peticiones, dispara }
}

const ventana = (url, mas = {}) => {
  const v = {
    url,
    frameType: 'top-level',
    enfocada: 0,
    llevada: null,
    focus: async () => (v.enfocada++, v),
    navigate: async (u) => ((v.llevada = u), v),
    ...mas,
  }
  return v
}

const toca = (sw, u) => sw.dispara('notificationclick', { notification: { close: () => {}, data: { u } } })

test('no intercepta peticiones ni guarda páginas', () => {
  assert.equal(carga().oyentes.fetch, undefined)
  assert.doesNotMatch(codigo, /caches\./)
})

test('el aviso lleva título, texto, grupo y destino', async () => {
  const sw = carga()
  await sw.dispara('push', { data: { json: () => ({ t: 'Se rompió', b: 'jig @71', u: '/c/jig/cambio/71', tag: 'roto' }) } })
  const [titulo, o] = sw.avisos[0]
  assert.equal(titulo, 'Se rompió')
  assert.equal(o.body, 'jig @71')
  assert.equal(o.tag, 'roto')
  assert.equal(o.renotify, true)
  assert.equal(o.data.u, origen + '/c/jig/cambio/71')
})

test('sin carga, o con una que no se entiende, también se enseña un aviso', async () => {
  const sw = carga()
  await sw.dispara('push', { data: null })
  await sw.dispara('push', {
    data: {
      json: () => {
        throw new SyntaxError('no es JSON')
      },
    },
  })
  assert.equal(sw.avisos.length, 2)
  for (const [titulo, o] of sw.avisos) {
    assert.equal(titulo, 'jighub')
    assert.ok(o.body)
    assert.equal(o.tag, undefined)
  }
})

test('no abre nada de otro origen', async () => {
  for (const u of ['https://otro.test/x', '//otro.test/x', 'javascript:alert(1)', 'data:text/html,x', undefined]) {
    const sw = carga()
    await toca(sw, u)
    assert.deepEqual(sw.abiertas, [origen + '/'], String(u))
  }
})

test('reutiliza la ventana abierta, y si no se deja llevar abre otra', async () => {
  const misma = ventana(origen + '/para-mirar')
  const otra = ventana(origen + '/')
  let sw = carga([otra, misma])
  await toca(sw, '/para-mirar')
  assert.equal(misma.enfocada, 1)
  assert.equal(otra.llevada, null)

  sw = carga([otra])
  await toca(sw, '/para-mirar')
  assert.equal(otra.llevada, origen + '/para-mirar')
  assert.equal(otra.enfocada, 1)
  assert.deepEqual(sw.abiertas, [])

  const terca = ventana(origen + '/', { navigate: async () => Promise.reject(new TypeError('sin control')) })
  sw = carga([terca])
  await toca(sw, '/para-mirar')
  assert.equal(terca.enfocada, 0)
  assert.deepEqual(sw.abiertas, [origen + '/para-mirar'])
})

test('si el navegador cambia la suscripción, se vuelve a apuntar', async () => {
  const sw = carga()
  const nueva = { endpoint: 'https://push.test/2', getKey: () => new Uint8Array([251, 255]).buffer }
  const vieja = { endpoint: 'https://push.test/1', options: { applicationServerKey: new Uint8Array([4]).buffer } }
  await sw.dispara('pushsubscriptionchange', { newSubscription: nueva, oldSubscription: vieja })
  const [ruta, o] = sw.peticiones[0]
  assert.equal(ruta, '/push/dispositivo')
  assert.equal(JSON.parse(o.body).reatar, true)
  assert.equal(o.method, 'POST')
  const c = JSON.parse(o.body)
  assert.equal(c.endpoint, 'https://push.test/2')
  assert.equal(c.p256dh, '-_8')
  assert.equal(c.nombre, 'iPhone')
  assert.equal(c.anterior, 'https://push.test/1')
})

test('sin la suscripción anterior no se apunta nada y la que haya se suelta', async () => {
  let bajas = 0
  const sus = { unsubscribe: async () => bajas++ }
  let sw = carga()
  await sw.dispara('pushsubscriptionchange', { newSubscription: sus })
  sw = carga([], sus)
  await sw.dispara('pushsubscriptionchange', {})
  assert.equal(bajas, 2)
  assert.deepEqual(sw.peticiones, [])
})

test('los iconos del manifiesto existen y la app no sale de su origen', () => {
  const m = JSON.parse(fs.readFileSync(new URL('manifest.webmanifest', pwa), 'utf8'))
  assert.equal(m.display, 'standalone')
  assert.equal(m.start_url, '/')
  assert.equal(m.scope, '/')
  // Los iconos no son archivos del árbol: los dibuja internal/marca y telefono.go registra la ruta de cada uno.
  const lee = (p) => fs.readFileSync(new URL('../../internal/' + p, import.meta.url), 'utf8')
  const rutas = lee('web/telefono.go').match(/range \[\]string\{([^}]*\.png[^}]*)\}\s*\{\s*g\.HandleFunc\("GET \/pwa\/"\+name/)
  assert.ok(rutas, 'telefono.go no registra las rutas /pwa/<icono>')
  const dibujos = lee('marca/marca.go')
  assert.ok(m.icons.length > 0)
  for (const i of m.icons) {
    assert.ok(i.src.startsWith('/pwa/'), i.src)
    const nombre = i.src.slice('/pwa/'.length)
    assert.ok(rutas[1].includes(`"${nombre}"`), `sin ruta: ${i.src}`)
    const [lado] = i.sizes.split('x')
    assert.ok(dibujos.includes(`"${nombre}": tile(Simbolo, ${lado},`), `sin dibujo de ${i.sizes}: ${i.src}`)
  }
})
