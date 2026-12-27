// Precarga: al acercar el cursor o poner el dedo en un enlace se pide su página, y el clic usa la que ya viene de camino.
// El servidor no deja que una precarga escriba nada (internal/web/precarga.go). Aquí: una a la vez, con tope por minuto,
// nunca con ahorro de datos, dura unos segundos y se tira con cualquier otra petición, envío o cambio de pestaña, también de
// otra ventana.
const VIDA = 8000
const TOPE = 30 // por minuto
const CURSOR = 65 // ms encima de un enlace: pasar por encima no cuenta
const DEDO = 40 // ms sin mover: desplazar la página no cuenta

// La dirección que un clic en `a` pediría por hx-boost, o null si no es de las que se adelantan.
export function destino(a, aqui) {
  const href = a?.getAttribute('href')
  if (!href || a.target || a.closest('[hx-boost="false"], [hx-disable]')) return null
  if (['download', 'hx-get', 'hx-post', 'hx-target', 'hx-confirm'].some((n) => a.hasAttribute(n))) return null
  const u = new URL(href, aqui.href)
  if (u.origin !== aqui.origin || u.pathname + u.search === aqui.pathname + aqui.search) return null
  if (/\/(crudo|descargar|salir|zip|static)(\/|$)/.test(u.pathname)) return null
  u.hash = ''
  return u.href
}

// Guarda una sola página, la del último enlace.
export function creaGuarda(pide, ahora = () => Date.now()) {
  let guardada = null
  let enVuelo = false
  let pedidas = []
  return {
    pide(url) {
      const t = ahora()
      pedidas = pedidas.filter((x) => t - x < 60000)
      if (enVuelo || pedidas.length >= TOPE || (guardada?.url === url && t - guardada.desde < VIDA)) return
      pedidas.push(t)
      enVuelo = true
      const respuesta = pide(url)
        .catch(() => null)
        .finally(() => (enVuelo = false))
      guardada = { url, desde: t, respuesta }
    },
    // La promesa de la página, una sola vez, si es la de url y no caducó.
    toma(url) {
      const p = guardada
      if (p?.url !== url) return null
      guardada = null
      return ahora() - p.desde < VIDA ? p.respuesta : null
    },
    olvida() {
      guardada = null
    },
  }
}

// El XHR que htmx ya abrió contesta con lo precargado, sin salir a la red.
export function contesta(xhr, r) {
  const fijo = (value) => ({ configurable: true, value })
  Object.defineProperties(xhr, {
    readyState: fijo(4),
    status: fijo(200),
    response: fijo(r.texto),
    responseText: fijo(r.texto),
    responseURL: fijo(r.url),
  })
  xhr.getResponseHeader = (n) => r.cabeceras.get(n)
  xhr.getAllResponseHeaders = () => [...r.cabeceras].map(([k, v]) => `${k}: ${v}\r\n`).join('')
  xhr.onload()
}

// La página precargada se ha visto: se cuenta la visita y, si marca algo como visto, un HEAD lo marca.
export function usada(r, pide = fetch, avisa = (u, c) => navigator.sendBeacon(u, c)) {
  // keepalive: sale aunque la página se cierre enseguida.
  const v = r.cabeceras.get('Jh-Visita')
  if (v) avisa('/precarga/usada', new URLSearchParams({ v }))
  if (r.cabeceras.get('Jh-Al-Usar')) return pide(r.url, { method: 'HEAD', headers: { 'HX-Request': 'true', 'HX-Boosted': 'true' }, keepalive: true }).catch(() => {})
}

// Lo que se envía desde cualquier ventana (cerrar sesión, cambiar de cuenta, guardar) deja viejo lo precargado en todas.
export function entreVentanas(olvida, canal = new BroadcastChannel('jh-precarga')) {
  canal.onmessage = olvida
  return () => {
    olvida()
    canal.postMessage(1)
  }
}

function instala(doc) {
  const red = navigator.connection
  if (red?.saveData || /2g/.test(red?.effectiveType ?? '')) return
  const guarda = creaGuarda((url) =>
    fetch(url, {
      headers: { 'HX-Request': 'true', 'HX-Boosted': 'true', 'HX-Current-URL': location.href, 'Jh-Precarga': '1' },
      priority: 'low',
      signal: AbortSignal.timeout(VIDA),
    }).then(async (r) => (r.status === 200 && !r.redirected ? { texto: await r.text(), url: r.url, cabeceras: r.headers } : null)),
  )

  let espera
  const acerca = (e, ms) => {
    clearTimeout(espera)
    const url = destino(e.target.closest?.('a[href]'), location)
    if (url) espera = setTimeout(() => guarda.pide(url), ms)
  }
  doc.addEventListener('pointerover', (e) => e.pointerType === 'mouse' && acerca(e, CURSOR))
  doc.addEventListener('touchstart', (e) => acerca(e, DEDO), { passive: true })
  doc.addEventListener('touchmove', () => clearTimeout(espera), { passive: true })

  const cambia = entreVentanas(() => guarda.olvida())
  doc.addEventListener('submit', cambia, true)
  doc.addEventListener('visibilitychange', () => guarda.olvida())
  doc.addEventListener('htmx:beforeSend', (e) => {
    const { xhr, boosted, requestConfig, pathInfo } = e.detail
    clearTimeout(espera)
    let llega = null
    if (boosted && requestConfig.verb === 'get') {
      const u = new URL(pathInfo.finalRequestPath, location.href)
      u.hash = ''
      llega = guarda.toma(u.href)
    }
    // Cualquier otra petición puede haber cambiado lo que se guardó.
    if (!llega) return requestConfig.verb === 'get' ? guarda.olvida() : cambia()
    const envia = xhr.send.bind(xhr)
    const aborta = xhr.abort.bind(xhr)
    let cortada = false
    xhr.abort = () => {
      cortada = true
      xhr.onabort?.()
    }
    xhr.send = (cuerpo) =>
      llega.then((r) => {
        if (cortada) return
        if (!r) {
          xhr.abort = aborta
          return envia(cuerpo)
        }
        contesta(xhr, r)
        usada(r)
      })
  })
}

if (typeof document !== 'undefined') instala(document)
