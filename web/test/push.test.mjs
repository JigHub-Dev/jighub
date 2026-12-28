// La lógica de los avisos en la página (push.js y reata.js), sin navegador. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { DUENO, REATADO, VISTO, aBytes, aTexto, envia, estado, huella, nombre, suscribe, tocaReatar } from '../src/js/push.js'
import { reata } from '../src/js/reata.js'

const IPHONE = 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Mobile/15E148'
const ANDROID = 'Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Mobile Safari/537.36'
const CLAVE = aTexto(new Uint8Array([4, 251, 255, 1]))

const susc = (clave = CLAVE) => ({
  endpoint: 'https://push.test/1',
  options: { applicationServerKey: aBytes(clave).buffer },
  getKey: (n) => new Uint8Array(n === 'auth' ? [1, 2] : [251, 255]).buffer,
  baja: 0,
  async unsubscribe() {
    this.baja++
  },
})

test('base64url sin relleno, ida y vuelta', () => {
  assert.equal(aTexto(new Uint8Array([251, 255])), '-_8')
  assert.deepEqual([...aBytes('-_8')], [251, 255])
})

test('la huella es el SHA-256 en hexadecimal de la dirección', async () => {
  assert.equal(await huella('abc'), 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
})

test('el dispositivo se nombra por sistema y navegador', () => {
  assert.equal(nombre({ userAgent: IPHONE }), 'iPhone')
  assert.equal(nombre({ userAgent: ANDROID }), 'Android · Chrome')
  assert.equal(nombre({ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Version/18.0 Safari/605.1.15', maxTouchPoints: 5 }), 'iPad · Safari')
})

test('envía lo que pide el contrato', async () => {
  let visto
  const status = await envia(susc(), { userAgent: ANDROID }, async (ruta, o) => ((visto = [ruta, o]), { status: 204 }), 'America/Bogota')
  assert.equal(status, 204)
  assert.equal(visto[0], '/push/dispositivo')
  assert.deepEqual(JSON.parse(visto[1].body), { endpoint: 'https://push.test/1', p256dh: '-_8', auth: 'AQI', tz: 'America/Bogota', nombre: 'Android · Chrome' })
  assert.equal(await envia(susc(), { userAgent: ANDROID }, async () => Promise.reject(new TypeError('sin red'))), 0)
})

test('una suscripción de otra clave se cambia; la de la misma se reutiliza', async () => {
  const pedidas = []
  const gestor = (hay) => ({ getSubscription: async () => hay, subscribe: async (o) => (pedidas.push(o), 'nueva') })
  const misma = susc()
  assert.equal(await suscribe(gestor(misma), CLAVE), misma)
  const vieja = susc('AQID')
  assert.equal(await suscribe(gestor(vieja), CLAVE), 'nueva')
  assert.equal(vieja.baja, 1)
  assert.equal(pedidas.length, 1)
  assert.equal(pedidas[0].userVisibleOnly, true)
})

test('en iPhone sin instalar se explica cómo; con permiso negado no hay botón', () => {
  globalThis.document = { documentElement: { lang: 'es' } } // los textos se comprueban en español
  const sin = estado({ compatible: false, ios: true, instalado: false })
  assert.equal(sin.boton, false)
  assert.match(sin.texto, /pantalla de inicio/)
  assert.doesNotMatch(estado({ compatible: false, ios: false }).texto, /pantalla de inicio/)
  assert.equal(estado({ compatible: true, permiso: 'denied' }).boton, false)
  assert.equal(estado({ compatible: true, permiso: 'granted', enLista: true }).boton, false)
  assert.equal(estado({ compatible: true, permiso: 'granted', enLista: false }).boton, true)
  assert.equal(estado({ compatible: true, permiso: 'default', enLista: false }).boton, true)
  delete globalThis.document
})

const almacen = (inicial = {}) => {
  const m = new Map(Object.entries(inicial))
  return { getItem: (k) => m.get(k) ?? null, setItem: (k, v) => m.set(k, v), removeItem: (k) => m.delete(k) }
}

function escena({ usuario = 'ana', dueno = 'ana', permiso = 'granted', sus = susc(), sesion = almacen() } = {}) {
  const pedidas = []
  const registro = { pushManager: { getSubscription: async () => sus, subscribe: async () => assert.fail('no debía suscribir') } }
  return {
    pedidas,
    sesion,
    usuario,
    local: almacen({ [DUENO]: dueno }),
    nav: { userAgent: ANDROID, serviceWorker: { getRegistration: async () => registro } },
    permiso: () => permiso,
    tz: 'UTC',
    pide: async (ruta) => (pedidas.push(ruta), { ok: true, status: 204, json: async () => ({ clave: CLAVE }) }),
  }
}

test('vuelve a atar una vez por pestaña', async () => {
  const e = escena()
  await reata(e)
  await reata(e)
  assert.deepEqual(e.pedidas, ['/push/clave', '/push/dispositivo'])
})

test('sin suscripción, sin permiso o con otra cuenta no pide nada', async () => {
  for (const e of [escena({ sus: null }), escena({ permiso: 'default' }), escena({ dueno: 'otra' })]) {
    await reata(e)
    assert.deepEqual(e.pedidas, [])
  }
})

test('al quedarse sin sesión, la siguiente entrada vuelve a atar', async () => {
  const sesion = almacen({ [REATADO]: 'ana' })
  await reata(escena({ usuario: '', sesion }))
  const e = escena({ sesion })
  await reata(e)
  assert.equal(e.pedidas.length, 2)
})

test('si cambió la clave de la instalación, dice qué dirección sustituye', async () => {
  let cuerpoVisto
  const nueva = { ...susc(), endpoint: 'https://push.test/2' }
  const e = escena({ sus: susc('AQID') })
  const registro = await e.nav.serviceWorker.getRegistration('/')
  registro.pushManager.subscribe = async () => nueva
  e.pide = async (ruta, o) => {
    if (ruta !== '/push/dispositivo') return { ok: true, status: 200, json: async () => ({ clave: CLAVE }) }
    cuerpoVisto = JSON.parse(o.body)
    return { status: 204 }
  }
  await reata(e)
  assert.equal(cuerpoVisto.endpoint, 'https://push.test/2')
  assert.equal(cuerpoVisto.anterior, 'https://push.test/1')
})

test('el reatado lo dice y, si el dispositivo se dio de baja, deja de intentarlo', async () => {
  let dado = false
  let cuerpoVisto
  const sus = { ...susc(), unsubscribe: async () => (dado = true) }
  const e = escena({ sus })
  e.pide = async (ruta, o) => {
    if (ruta !== '/push/dispositivo') return { ok: true, status: 200, json: async () => ({ clave: CLAVE }) }
    cuerpoVisto = JSON.parse(o.body)
    return { status: 410 }
  }
  await reata(e)
  assert.equal(cuerpoVisto.reatar, true)
  assert.equal(cuerpoVisto.anterior, undefined)
  assert.equal(dado, true)
  assert.equal(e.local.getItem(DUENO), null)
})

test('el código del reatado solo se pide donde hay algo que hacer', () => {
  const con = almacen({ [DUENO]: 'ana' })
  assert.equal(tocaReatar('ana', con, almacen({})), true)
  assert.equal(tocaReatar('ana', con, almacen({ [REATADO]: 'ana' })), false)
  assert.equal(tocaReatar('ana', almacen({}), almacen({})), false)
  assert.equal(tocaReatar('otra', con, almacen({})), false)
  assert.equal(tocaReatar('', con, almacen({})), false)
  assert.equal(tocaReatar('', con, almacen({ [REATADO]: 'ana' })), true)
  assert.equal(tocaReatar('', con, almacen({ [VISTO]: 'x' })), true)
})
