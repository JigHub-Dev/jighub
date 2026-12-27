// Lógica de web/src/islands/vivo-sse.js con un DOM y un EventSource de juguete y un reloj manual. Se corre con:
//   node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { creaVivo, retroceso, RESPONDIENDO, TOPE_RETROCESO_MS } from '../src/islands/vivo-sse.js'

function entorno(url = '/equipo/jig/eventos') {
  let ahora = 0
  let id = 0
  const plazos = new Map()
  const reloj = {
    setTimeout: (f, ms) => (plazos.set(++id, { f, en: ahora + ms }), id),
    clearTimeout: (n) => plazos.delete(n),
    avanza(ms) {
      const fin = ahora + ms
      for (;;) {
        const sig = [...plazos.entries()].filter(([, p]) => p.en <= fin).sort((a, b) => a[1].en - b[1].en)[0]
        if (!sig) break
        plazos.delete(sig[0])
        ahora = sig[1].en
        sig[1].f()
      }
      ahora = fin
    },
  }
  const fuentes = []
  class ES {
    constructor(u) {
      this.url = u
      this.cerrada = false
      this.escuchas = {}
      fuentes.push(this)
    }
    addEventListener(n, f) {
      this.escuchas[n] = f
    }
    close() {
      this.cerrada = true
    }
    abre() {
      this.onopen()
    }
    emite(nombre = 'message') {
      if (nombre === 'message') this.onmessage({ data: '{}' })
      else this.escuchas[nombre]({ data: '{}' })
    }
    cae() {
      this.onerror()
    }
  }
  const pedidos = []
  const mk = (extra) => {
    const el = {
      dataset: { vivoSse: url },
      matches: (s) => s === '[data-vivo-sse]',
      dispatchEvent: (e) => pedidos.push(e.type),
      ...extra,
    }
    return el
  }
  const indicador = { dataset: { vivoEstado: '' }, hidden: true }
  const doc = {
    hidden: false,
    menuAbierto: false,
    respondiendo: false,
    marcas: [mk()],
    querySelectorAll(sel) {
      if (sel === '[data-posponer][open]') return this.menuAbierto ? [{}] : []
      if (sel === RESPONDIENDO) return this.respondiendo ? [{}] : []
      if (sel === '[data-vivo-sse]') return this.marcas
      if (sel === '[data-vivo-estado]') return [indicador]
      return []
    },
    querySelector(sel) {
      return this.querySelectorAll(sel)[0] || null
    },
  }
  class Evento {
    constructor(type) {
      this.type = type
    }
  }
  const v = creaVivo({ doc, EventSource: ES, Evento, ...reloj, azar: () => 0.5 })
  return { v, doc, fuentes, pedidos, reloj, indicador }
}

test('una sola conexión por proyecto aunque conecta() se llame muchas veces', () => {
  const { v, fuentes } = entorno()
  v.conecta()
  v.conecta()
  v.conecta()
  assert.equal(fuentes.length, 1)
  assert.equal(fuentes[0].url, '/equipo/jig/eventos')
})

test('una ráfaga de señales se junta en una sola petición tras 300 ms', () => {
  const { v, fuentes, pedidos, reloj } = entorno()
  v.conecta()
  fuentes[0].abre()
  for (let i = 0; i < 5; i++) {
    fuentes[0].emite()
    reloj.avanza(100)
  }
  assert.deepEqual(pedidos, [], 'todavía dentro de la ventana')
  reloj.avanza(300)
  assert.deepEqual(pedidos, ['vivo'])
  fuentes[0].emite('estado')
  reloj.avanza(300)
  assert.deepEqual(pedidos, ['vivo', 'vivo'])
})

test('las señales seguidas no aplazan la petición sin fin', () => {
  const { v, reloj, fuentes, pedidos } = entorno()
  v.conecta()
  fuentes[0].abre()
  for (let i = 0; i < 100; i++) {
    fuentes[0].emite()
    reloj.avanza(50)
  }
  assert.equal(pedidos.length, 2, 'una cada 2 s mientras no paran')
  reloj.avanza(300)
  assert.equal(pedidos.length, 3, 'y la última al parar')
  reloj.avanza(5000)
  assert.equal(pedidos.length, 3)
})

test('con la pestaña oculta no se pide; al volver a verse se refresca una vez', () => {
  const { v, doc, fuentes, pedidos, reloj } = entorno()
  v.conecta()
  fuentes[0].abre()
  doc.hidden = true
  fuentes[0].emite()
  reloj.avanza(1000)
  assert.deepEqual(pedidos, [])
  doc.hidden = false
  v.alVolver()
  assert.deepEqual(pedidos, ['vivo'])
})

test('una pestaña oculta suelta el flujo y lo abre al volver', () => {
  const { v, doc, fuentes, pedidos, reloj } = entorno()
  v.conecta()
  fuentes[0].abre()
  doc.hidden = true
  v.alVolver()
  assert.ok(fuentes[0].cerrada)
  v.conecta()
  reloj.avanza(60000)
  assert.equal(fuentes.length, 1)
  doc.hidden = false
  v.alVolver()
  assert.equal(fuentes.length, 2)
  assert.deepEqual(pedidos, ['vivo'])
})

test('cargada en segundo plano no abre hasta verse', () => {
  const { v, doc, fuentes } = entorno()
  doc.hidden = true
  v.conecta()
  assert.equal(fuentes.length, 0)
  doc.hidden = false
  v.alVolver()
  assert.equal(fuentes.length, 1)
})

test('con «Posponer» abierto la señal queda pendiente y se aplica una vez al cerrarse', () => {
  const { v, doc, fuentes, pedidos, reloj } = entorno()
  const menu = { matches: (s) => s === '[data-posponer]', open: false }
  const cierraMenu = () => {
    doc.menuAbierto = false
    v.alAlternar({ target: menu })
  }
  v.conecta()
  fuentes[0].abre()
  doc.menuAbierto = true
  fuentes[0].emite('estado')
  reloj.avanza(1000)
  v.conecta()
  assert.deepEqual(pedidos, [], 'con el menú abierto no se pide')
  cierraMenu()
  assert.deepEqual(pedidos, ['vivo'])
  doc.menuAbierto = true
  cierraMenu()
  assert.deepEqual(pedidos, ['vivo'], 'sin señal pendiente, cerrar el menú no pide nada')
})

test('con una respuesta a medias la señal queda pendiente y no repinta el formulario', () => {
  const { v, doc, fuentes, pedidos, reloj } = entorno()
  v.conecta()
  fuentes[0].abre()
  doc.respondiendo = true
  fuentes[0].emite('estado')
  reloj.avanza(1000)
  assert.deepEqual(pedidos, [])
  doc.respondiendo = false
  v.conecta() // el envío intercambia la página
  assert.deepEqual(pedidos, ['vivo'])
})

test('el indicador pasa a «en-vivo» al abrir y a «reconectando» al caer', () => {
  const { v, fuentes, indicador } = entorno()
  v.conecta()
  assert.equal(indicador.hidden, true, 'sin conexión confirmada no se muestra nada')
  fuentes[0].abre()
  assert.equal(indicador.dataset.vivoEstado, 'en-vivo')
  assert.equal(indicador.hidden, false)
  fuentes[0].cae()
  assert.equal(indicador.dataset.vivoEstado, 'reconectando')
})

test('al caer reintenta con retroceso, y al reconectar vuelve a pedir todo', () => {
  const { v, fuentes, pedidos, reloj } = entorno()
  v.conecta()
  fuentes[0].abre()
  fuentes[0].cae()
  assert.equal(fuentes[0].cerrada, true)
  reloj.avanza(999)
  assert.equal(fuentes.length, 1, 'aún no pasó el primer retroceso (1 s)')
  reloj.avanza(1)
  assert.equal(fuentes.length, 2)
  fuentes[1].cae() // segundo fallo: 2 s
  reloj.avanza(1999)
  assert.equal(fuentes.length, 2)
  reloj.avanza(1)
  assert.equal(fuentes.length, 3)
  fuentes[2].abre()
  reloj.avanza(300)
  assert.deepEqual(pedidos, ['vivo'], 'la reconexión refresca una vez')
  assert.equal(v.estado(), 'en-vivo')
})

test('el retroceso crece, tiene tope y lleva algo de azar', () => {
  assert.equal(retroceso(0, () => 0.5), 1000)
  assert.equal(retroceso(3, () => 0.5), 8000)
  assert.equal(retroceso(20, () => 0.5), TOPE_RETROCESO_MS)
  assert.ok(retroceso(2, () => 0) < retroceso(2, () => 1))
})

test('el respaldo de htmx solo pasa con el flujo caído; las peticiones de este módulo siempre', () => {
  const { v, doc, fuentes } = entorno()
  const el = doc.marcas[0]
  const sondeo = () => {
    let anulado = false
    v.filtra({ target: el, detail: { requestConfig: {} }, preventDefault: () => (anulado = true) })
    return anulado
  }
  const delFlujo = () => {
    let anulado = false
    v.filtra({ target: el, detail: { requestConfig: { triggeringEvent: { type: 'vivo' } } }, preventDefault: () => (anulado = true) })
    return anulado
  }
  v.conecta()
  assert.equal(sondeo(), false, 'sin conexión confirmada el sondeo de respaldo pasa')
  fuentes[0].abre()
  assert.equal(sondeo(), true, 'con el flujo abierto el sondeo se anula')
  assert.equal(delFlujo(), false)
  fuentes[0].cae()
  assert.equal(sondeo(), false, 'caído, vuelve el sondeo')
})

test('al cambiar de proyecto cierra el flujo anterior; sin marca, lo cierra', () => {
  const { v, doc, fuentes } = entorno()
  v.conecta()
  doc.marcas[0].dataset.vivoSse = '/equipo/otro/eventos'
  v.conecta()
  assert.equal(fuentes.length, 2)
  assert.equal(fuentes[0].cerrada, true)
  doc.marcas = []
  v.conecta()
  assert.equal(fuentes[1].cerrada, true)
  assert.equal(v.url(), '')
})

// ---------- anuncios para lectores de pantalla ----------
import { creaAnuncios, diferencia, frase, ANUNCIO_ANTIRREBOTE_MS } from '../src/islands/vivo-sse.js'

globalThis.document = { documentElement: { lang: 'es' } } // lo que se comprueba son los textos en español

function entornoAnuncios() {
  let ahora = 0
  let id = 0
  const plazos = new Map()
  const dichos = []
  const region = { id: 'x' }
  const poller = { matches: (s) => s === '[data-vivo-sse]', getAttribute: () => '#x' }
  const doc = { querySelector: (s) => (s === 'h1' ? { textContent: ' Enjambre ' } : s === '#x' ? region : null) }
  let contenido = new Map()
  const a = creaAnuncios({
    doc,
    anuncia: (m) => dichos.push(m),
    setTimeout: (f, ms) => (plazos.set(++id, { f, en: ahora + ms }), id),
    clearTimeout: (n) => plazos.delete(n),
    ahora: () => ahora,
    huella: () => contenido,
  })
  const avanza = (ms) => {
    const fin = ahora + ms
    for (;;) {
      const sig = [...plazos.entries()].filter(([, p]) => p.en <= fin).sort((x, y) => x[1].en - y[1].en)[0]
      if (!sig) break
      plazos.delete(sig[0])
      ahora = sig[1].en
      sig[1].f()
    }
    ahora = fin
  }
  const refresca = (nuevo) => {
    a.antes({ detail: { elt: poller } })
    contenido = new Map(nuevo)
    a.despues({ detail: { elt: poller } })
  }
  contenido = new Map([['a', 1]])
  return { refresca, avanza, dichos, a, poller, cambia: (nuevo) => (contenido = new Map(nuevo)) }
}

test('se anuncia aunque el refresco pinte en otro elemento: al asentarse, htmx da el destino y no quien pidió', () => {
  const { a, avanza, dichos, poller, cambia } = entornoAnuncios()
  a.antes({ detail: { elt: poller } })
  cambia([['a', 1], ['b', 1]])
  a.despues({ detail: { elt: { id: 'inicio-arriba' }, requestConfig: { elt: poller } } })
  avanza(ANUNCIO_ANTIRREBOTE_MS)
  assert.equal(dichos.length, 1)
})

test('diferencia cuenta filas nuevas y quitadas, con repetidas', () => {
  const antes = new Map([['a', 1], ['b', 2]])
  const despues = new Map([['a', 1], ['b', 1], ['c', 2]])
  assert.deepEqual(diferencia(antes, despues), { nuevos: 2, quitados: 1 })
  assert.deepEqual(diferencia(antes, antes), { nuevos: 0, quitados: 0 })
})

test('frase en singular, plural y sin nombre', () => {
  assert.equal(frase('Enjambre', 1, 0), 'Se actualizó Enjambre: 1 cambio nuevo.')
  assert.equal(frase('', 2, 0), 'Se actualizó la lista: 2 cambios nuevos.')
  assert.equal(frase('Enjambre', 0, 3), 'Se actualizó Enjambre: 3 elementos menos.')
})

test('un refresco sin cambios no anuncia nada', () => {
  const { refresca, avanza, dichos } = entornoAnuncios()
  refresca([['a', 1]])
  avanza(5000)
  assert.deepEqual(dichos, [])
})

test('varios refrescos seguidos se resumen en un solo aviso', () => {
  const { refresca, avanza, dichos } = entornoAnuncios()
  refresca([['a', 1], ['b', 1]])
  avanza(200)
  refresca([['a', 1], ['b', 1], ['c', 1]])
  avanza(799)
  assert.deepEqual(dichos, [])
  avanza(1)
  assert.deepEqual(dichos, ['Se actualizó Enjambre: 2 cambios nuevos.'])
})

test('entre dos avisos pasan al menos 8 s', () => {
  const { refresca, avanza, dichos } = entornoAnuncios()
  refresca([['a', 1], ['b', 1]])
  avanza(800)
  assert.equal(dichos.length, 1)
  refresca([['a', 1], ['b', 1], ['c', 1]])
  avanza(3000)
  assert.equal(dichos.length, 1, 'todavía dentro de la espera')
  avanza(5000)
  assert.equal(dichos.length, 2)
})
