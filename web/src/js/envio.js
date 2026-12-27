// Que no se pierda lo escrito. Dos piezas:
//  - Un envío que falla no cambia la página: se enseña el motivo (el servidor lo manda en X-Jighub-Aviso, internal/web/envio.go).
//    Las páginas de error de una navegación sí se pintan.
//  - Los borradores de los campos de texto con data-enviar-con-cmd y un id sobreviven a recargar la página: localStorage, siete
//    días, separados por cuenta, hasta que el envío entra o se cierra la sesión.

import { avisaBaseVieja } from './base_vieja.js'
import { tx } from './idioma.js'
import { retiraResultado } from './resultado.js'

const AVISO = 'X-Jighub-Aviso'
const DESTINO = 'X-Jighub-Destino'
export const PREFIJO = 'jighub:borrador:'
const DIAS = 7

// porEstado es una función para que el idioma se mire al avisar.
const porEstado = (estado) =>
  ({
    401: tx('Your session expired. Sign in in another tab and send it again.', 'Tu sesión venció. Entra en otra pestaña y vuelve a enviarlo.'),
    403: tx('You don’t have permission to do this. Ask whoever manages the project.', 'No tienes permiso para hacer esto. Pídeselo a quien administra el proyecto.'),
    404: tx('That’s gone, or you can no longer see it.', 'Eso ya no está, o ya no puedes verlo.'),
    409: tx('Something changed in the meantime. Copy what you wrote and reload.', 'Algo cambió mientras tanto. Copia lo que escribiste y recarga.'),
    413: tx('It’s too large to send. Shorten it and send it again.', 'Es demasiado grande para enviarlo. Acórtalo y vuelve a enviar.'),
    429: tx('Too many requests in a row. Wait a minute and try again.', 'Demasiadas peticiones seguidas. Espera un minuto y vuelve a intentarlo.'),
  })[estado]

const decodifica = (s) => {
  try {
    return s ? decodeURIComponent(s) : ''
  } catch {
    return ''
  }
}

// estado 0: no hubo respuesta.
export function explica({ estado, aviso, escritura, escrito }) {
  let msg = decodifica(aviso) || porEstado(estado)
  if (!msg && !estado)
    msg = escritura
      ? tx('No response from the server. We don’t know if it was done: check in another tab before repeating it.', 'Sin respuesta del servidor. No sabemos si se hizo: compruébalo en otra pestaña antes de repetirlo.')
      : tx('No connection to the server. Try again when it’s back.', 'Sin conexión con el servidor. Reintenta cuando vuelva.')
  if (!msg)
    msg =
      escritura && estado >= 500
        ? tx(`The server failed (${estado}). We don’t know if it was done: check in another tab before repeating it.`, `El servidor falló (${estado}). No sabemos si se hizo: compruébalo en otra pestaña antes de repetirlo.`)
        : tx(`The server answered ${estado}. Try again in a few seconds.`, `El servidor respondió ${estado}. Reintenta en unos segundos.`)
  return escritura && escrito ? `${msg} ${tx('What you wrote is still here.', 'Lo que escribiste sigue aquí.')}` : msg
}

// Las cifras de la cabecera se piden solas al llegar un cambio, y las sugerencias mientras se escribe (data-sin-aviso).
export const sinPedirlo = (peticion) => peticion?.triggeringEvent?.type === 'jighub:vivo' || !!peticion?.elt?.hasAttribute?.('data-sin-aviso')

export const clave = (ruta, id, usuario) => (usuario && id ? `${PREFIJO}${ruta}:${id}:${usuario}` : null)

export function olvidaTodo(almacen, prefijo) {
  for (const k of Array.from({ length: almacen.length }, (_, i) => almacen.key(i))) if (k.startsWith(prefijo)) almacen.removeItem(k)
}

// Un doble clic no manda dos veces lo mismo: mientras un formulario está en camino, otro envío suyo con los mismos campos y el
// mismo botón no sale. Con otros datos (una casilla que se quita enseguida) sí sale.
export function repetidos(datos = (f) => new FormData(f)) {
  const escrito = new WeakMap()
  const enCamino = new WeakMap()
  const huella = (f, boton) =>
    JSON.stringify([boton?.name, boton?.value, [...datos(f)].map(([k, v]) => [k, typeof v === 'string' ? v : [v.name, v.size]])])
  return {
    envia(e) {
      const f = e.target
      if (!f?.matches?.('form')) return
      const h = huella(f, e.submitter)
      if (enCamino.get(f) !== h) return escrito.set(f, h)
      e.preventDefault()
      e.stopImmediatePropagation()
    },
    sale(e) {
      const { elt, requestConfig } = e.detail
      if (requestConfig?.verb === 'post' && escrito.has(elt)) enCamino.set(elt, escrito.get(elt))
    },
    vuelve(e) {
      enCamino.delete(e.detail.elt)
    },
  }
}

function arranca() {
  // En la ventana y en captura: antes que htmx y que cualquier otro oyente del envío.
  const freno = repetidos()
  window.addEventListener('submit', freno.envia, true)
  document.addEventListener('htmx:beforeSend', freno.sale)
  document.addEventListener('htmx:afterRequest', freno.vuelve)

  const usuario = () => document.querySelector('[data-island=paleta]')?.dataset.usuario || ''
  const claveDe = (t) => clave(location.pathname, t.id, usuario())
  const CAMPOS = 'textarea[data-enviar-con-cmd][id]'
  const base = (t) => t.form?.querySelector('input[name=base]')?.value // sobre qué revisión se escribió
  const temporizadores = new Map()

  const guardaYa = (t) => {
    clearTimeout(temporizadores.get(t))
    const k = claveDe(t)
    if (!k) return
    try {
      if (t.value === t.defaultValue || !t.value.trim() || t.value.length > 40000) localStorage.removeItem(k)
      else localStorage.setItem(k, JSON.stringify({ v: t.value, base: base(t), hasta: Date.now() + DIAS * 864e5 }))
    } catch {}
  }
  const borra = (form) => {
    for (const t of form.querySelectorAll(CAMPOS)) {
      clearTimeout(temporizadores.get(t))
      try {
        const k = claveDe(t)
        if (k) localStorage.removeItem(k)
      } catch {}
    }
  }
  const repone = (raiz) => {
    for (const t of raiz.querySelectorAll(CAMPOS)) {
      if (t.dataset.borrador) continue
      const k = claveDe(t)
      if (!k) continue
      t.dataset.borrador = '1'
      try {
        const d = JSON.parse(localStorage.getItem(k) || 'null')
        if (!d || d.hasta < Date.now()) {
          if (d) localStorage.removeItem(k)
          continue
        }
        if (t.value === t.defaultValue && d.v !== t.defaultValue) {
          t.value = d.v
          if (d.base !== undefined && d.base !== base(t)) avisaBaseVieja(t)
          const det = t.closest('details')
          if (det) det.open = true // el editor desplegable donde se dejó el borrador vuelve a verse abierto
        }
      } catch {}
    }
  }

  document.addEventListener('input', (e) => {
    const t = e.target
    if (!t || !t.matches || !t.matches(CAMPOS)) return
    clearTimeout(temporizadores.get(t))
    temporizadores.set(t, setTimeout(() => guardaYa(t), 400))
  })
  document.addEventListener('submit', (e) => {
    const f = e.target
    if (!f || !f.querySelectorAll) return
    if (new URL(f.action, location.href).pathname === '/salir') {
      try {
        olvidaTodo(localStorage, PREFIJO)
        olvidaTodo(localStorage, 'jighub:conserva:')
      } catch {}
      return
    }
    // htmx ya detuvo el envío: se guarda al momento y se borra solo si entra. Un envío del navegador no dice cómo acabó.
    if (e.defaultPrevented) f.querySelectorAll(CAMPOS).forEach(guardaYa)
    else borra(f)
  })
  document.addEventListener('htmx:beforeOnLoad', (e) => {
    const { elt, xhr, requestConfig } = e.detail
    if (elt?.matches?.('form') && requestConfig?.verb !== 'get' && xhr.status < 400) borra(elt)
  })
  document.addEventListener('htmx:load', (e) => repone(e.target && e.target.querySelectorAll ? e.target : document))
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', () => repone(document))
  else repone(document)

  // Una navegación que acaba en una página de error de jighub la enseña; lo demás que trae motivo no toca la página.
  document.addEventListener('htmx:beforeSwap', (e) => {
    const { xhr, requestConfig, boosted, target } = e.detail
    if (xhr.status < 400 || !xhr.getResponseHeader(AVISO)) return
    const pagina = /^\s*text\/html\s*(;|$)/i.test(xhr.getResponseHeader('Content-Type') || '')
    const navega = requestConfig.verb === 'get' && boosted && target === document.body && pagina
    e.detail.shouldSwap = navega
    e.detail.isError = !navega
  })

  const falla = (e, estado) => {
    const { elt, xhr, requestConfig } = e.detail
    if (sinPedirlo(requestConfig)) return
    const escritura = !!requestConfig && requestConfig.verb !== 'get'
    const campos = elt?.closest?.('form')?.querySelectorAll('textarea, input[type=text], input:not([type])') || []
    const escrito = [...campos].some((c) => c.value !== c.defaultValue && c.value.trim())
    const destino = decodifica(xhr?.getResponseHeader(DESTINO))
    let enlace = null
    if (estado === 401) enlace = { texto: tx('Sign in', 'Entrar'), href: '/entrar' }
    else if (/^\/(?![/\\])/.test(destino) && new URL(destino, location.href).pathname !== location.pathname)
      enlace = { texto: tx('View', 'Ver'), href: destino }
    if (escritura) retiraResultado(document)
    window.jighub.toast(explica({ estado, aviso: xhr?.getResponseHeader(AVISO), escritura, escrito }), 'peligro', enlace)
  }
  document.addEventListener('htmx:responseError', (e) => falla(e, e.detail.xhr.status))
  document.addEventListener('htmx:sendError', (e) => falla(e, 0))
  document.addEventListener('htmx:timeout', (e) => falla(e, 0))
}

if (typeof document !== 'undefined') arranca()
