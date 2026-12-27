// Pantallas vivas por SSE: una sola conexión `EventSource` por pestaña y proyecto (no una por componente).
//
// Cualquier elemento con data-vivo-sse="<URL del flujo>" dice «refréscame cuando algo cambie» y a la vez nombra el flujo:
// el sondeo oculto de Enjambre, Verificación, Aprobaciones y Avisos, y la franja de estado. Cuando llega una señal se
// espera 300 ms (para juntar ráfagas; si no paran de llegar, como mucho 2 s desde la primera) y a cada uno de esos elementos se le manda el evento `vivo`, que su hx-trigger
// convierte en la misma petición htmx de siempre (mismo fragmento, mismo destino). Con la pestaña oculta se cierra el flujo y no se pide nada;
// al volver a verse se refresca una vez. Con el menú «Posponer» abierto tampoco (el morph lo cerraría): la señal queda
// pendiente y se aplica al cerrarse. Igual con una respuesta a medias en un formulario `data-responder` (el morph la borraría).
//
// El sondeo htmx (`every 30s`) queda de respaldo: solo se deja pasar mientras el flujo no está conectado.
// Si el flujo se cae se reconecta con retroceso exponencial y la franja lo dice («Reconectando…»).
// El servidor no manda títulos ni cuerpos, solo {tipo, tx}: la señal únicamente significa «vuelve a pedir lo tuyo».
//
// Es una isla (data-island="vivo-sse" en el sondeo oculto y en la franja): el shell la descarga solo en las pantallas vivas y no
// pesa en el presupuesto de JS de las demás. montar/desmontar solo vuelven a mirar qué flujo hace falta; los oyentes de htmx y de
// visibilidad se ponen una vez, al cargar el módulo.

import { tx, txn } from '../js/idioma.js'

export const ESPERA_MS = 300
export const TOPE_ESPERA_MS = 2000
export const TOPE_RETROCESO_MS = 30000
const MENU_ABIERTO = '[data-posponer][open]'
// Un formulario con el foco, con texto escrito o con una opción marcada. El campo lleva placeholder=" " para saber si está vacío.
export const RESPONDIENDO =
  '[data-responder]:focus-within, [data-responder] textarea:not(:placeholder-shown), [data-responder] input:checked'

// Retroceso exponencial con algo de azar (±25 %) para que varias pestañas no vuelvan a la vez.
export const retroceso = (intento, azar = Math.random) =>
  Math.round(Math.min(TOPE_RETROCESO_MS, 1000 * 2 ** intento) * (0.75 + azar() * 0.5))

export function creaVivo({
  doc,
  EventSource,
  Evento,
  setTimeout,
  clearTimeout,
  azar = Math.random,
  espera = ESPERA_MS,
}) {
  let es = null
  let url = ''
  let estado = '' // '' | 'en-vivo' | 'reconectando'
  let intentos = 0
  let tReintento = 0
  let tAntirrebote = 0
  let tTope = 0 // plazo desde la primera señal sin atender: las seguidas no lo aplazan
  let hubo = false // ya hubo una conexión abierta en este flujo: la siguiente es una reconexión
  let pendiente = false // llegó algo con el menú abierto y todavía no se pidió

  const pinta = () => {
    if (!estado) return
    for (const el of doc.querySelectorAll('[data-vivo-estado]')) {
      el.dataset.vivoEstado = estado
      el.hidden = false
    }
  }

  const olvidaPlazos = () => {
    clearTimeout(tAntirrebote)
    clearTimeout(tTope)
    tAntirrebote = tTope = 0
  }

  const refresca = () => {
    olvidaPlazos()
    if (doc.hidden) return // al volver a verse se refresca una vez (visibilitychange)
    pendiente = !!(doc.querySelector(MENU_ABIERTO) || doc.querySelector(RESPONDIENDO))
    if (pendiente) return
    for (const el of doc.querySelectorAll('[data-vivo-sse]')) el.dispatchEvent(new Evento('vivo'))
    if (doc.dispatchEvent) doc.dispatchEvent(new Evento('jighub:vivo')) // las cifras de la cabecera
  }

  const senal = () => {
    clearTimeout(tAntirrebote)
    tAntirrebote = setTimeout(refresca, espera)
    if (!tTope) tTope = setTimeout(refresca, TOPE_ESPERA_MS)
  }

  const abre = () => {
    tReintento = 0
    if (doc.hidden) return // se abre al volver a verse (alVolver)
    es = new EventSource(url)
    es.onopen = () => {
      const reconexion = hubo
      hubo = true
      intentos = 0
      estado = 'en-vivo'
      pinta()
      // Mientras estuvo caído pudo cambiar algo y no hubo sondeo rápido: se vuelve a pedir todo.
      if (reconexion) senal()
    }
    es.onmessage = senal // eventos durables (land, incidente, aprobación…): sin nombre, el tipo va en los datos
    es.addEventListener('estado', senal) // cambios de estado (verde, carpetas): sin id
    es.onerror = () => {
      es.close()
      es = null
      estado = 'reconectando'
      pinta()
      doc.dispatchEvent?.(new Evento('jighub:flujo-cortado')) // acceso.js confirma si fue por el permiso
      tReintento = setTimeout(abre, retroceso(intentos++, azar))
    }
  }

  const cierra = () => {
    if (es) es.close()
    es = null
    clearTimeout(tReintento)
    olvidaPlazos()
    tReintento = 0
    url = ''
    estado = ''
    hubo = false
    pendiente = false
    intentos = 0
  }

  // Se llama al cargar la página y tras cada intercambio de htmx: abre, mantiene o cierra el flujo según lo que haya en pantalla.
  const conecta = () => {
    const el = doc.querySelector('[data-vivo-sse]')
    const dest = el ? el.dataset.vivoSse : ''
    if (dest !== url) {
      cierra()
      if (!dest) return
      url = dest
      abre()
    }
    pinta()
    if (pendiente) refresca() // un intercambio pudo llevarse el menú abierto sin que llegara su `toggle`
  }

  // `toggle` del menú «Posponer» (no burbujea: se escucha en captura).
  const alAlternar = (e) => {
    const el = e.target
    if (pendiente && el && el.matches && el.matches('[data-posponer]') && !el.open) refresca()
  }

  // Una pestaña oculta suelta su conexión: sin HTTP/2 hay seis por servidor, y el servidor limita los flujos por IP.
  const suelta = () => {
    if (es) es.close()
    es = null
    clearTimeout(tReintento)
    olvidaPlazos()
    tReintento = 0
    estado = ''
  }

  const alVolver = () => {
    if (!url) return
    if (doc.hidden) return suelta()
    if (!es) {
      clearTimeout(tReintento)
      abre()
    }
    refresca()
  }

  // Respaldo: con el flujo conectado se anulan los sondeos htmx; solo pasan los que manda este módulo (evento `vivo`).
  const filtra = (e) => {
    const el = e.target
    if (estado !== 'en-vivo' || !el || !el.matches || !el.matches('[data-vivo-sse]')) return
    const t = e.detail && e.detail.requestConfig && e.detail.requestConfig.triggeringEvent
    if (!t || t.type !== 'vivo') e.preventDefault()
  }

  return { conecta, alVolver, alAlternar, filtra, senal, cierra, estado: () => estado, url: () => url }
}

// ---------- anuncios para lectores de pantalla ----------
// Los refrescos por SSE o sondeo cambian la página sin que un lector se entere. Antes de cada petición vivo se guarda una huella
// del contenido de la región que se va a reemplazar; al asentarse el intercambio se compara y, si cambió algo, se dice UNA frase
// con el resumen («Se actualizó Enjambre: 2 cambios nuevos»), no cada fila. Las ráfagas (franja + lista, varias señales) se juntan
// en un antirrebote y entre dos avisos pasan al menos ESPERA_ENTRE_AVISOS_MS: el lector no se queda repitiendo.
// Las horas relativas («hace 3 min», elementos <time>) no cuentan como cambio. El foco no se toca.

export const ANUNCIO_ANTIRREBOTE_MS = 800
export const ESPERA_ENTRE_AVISOS_MS = 8000
const UNIDADES = 'li, tbody tr, dd, article, .fr-it'

// Huella de una región: texto de sus unidades más externas (sin <time>), con cuántas veces aparece cada una.
export function huellaDe(region) {
  const m = new Map()
  for (const u of region.querySelectorAll(UNIDADES)) {
    const padre = u.parentElement && u.parentElement.closest(UNIDADES)
    if (padre && region.contains(padre)) continue
    const copia = u.cloneNode(true)
    for (const t of copia.querySelectorAll('time')) t.remove()
    const txt = copia.textContent.replace(/\s+/g, ' ').trim()
    if (txt) m.set(txt, (m.get(txt) || 0) + 1)
  }
  return m
}

// Cuántas unidades hay nuevas y cuántas desaparecieron entre dos huellas.
export function diferencia(antes, despues) {
  let nuevos = 0
  let quitados = 0
  for (const [k, n] of despues) nuevos += Math.max(0, n - (antes.get(k) || 0))
  for (const [k, n] of antes) quitados += Math.max(0, n - (despues.get(k) || 0))
  return { nuevos, quitados }
}

export function frase(nombre, nuevos, quitados) {
  const base = tx('Updated ', 'Se actualizó ') + (nombre || tx('the list', 'la lista'))
  if (nuevos > 0) return base + ': ' + txn(nuevos, ['%s new change.', '%s new changes.'], ['%s cambio nuevo.', '%s cambios nuevos.'])
  if (quitados > 0) return base + ': ' + txn(quitados, ['%s item removed.', '%s items removed.'], ['%s elemento menos.', '%s elementos menos.'])
  return base + '.'
}

export function creaAnuncios({
  doc,
  anuncia,
  setTimeout,
  clearTimeout,
  ahora = Date.now,
  huella = huellaDe,
  antirrebote = ANUNCIO_ANTIRREBOTE_MS,
  entreAvisos = ESPERA_ENTRE_AVISOS_MS,
}) {
  const guardadas = new WeakMap() // elemento que pide -> huella previa
  let nuevos = 0
  let quitados = 0
  let hubo = false
  let timer = 0
  let ultimo = -Infinity

  const region = (el) => {
    const sel = el.getAttribute && el.getAttribute('hx-target')
    if (!sel || sel === 'this') return el
    return doc.querySelector(sel)
  }

  const nombre = () => {
    const h = doc.querySelector('h1')
    return h && h.textContent ? h.textContent.trim() : ''
  }

  const emite = () => {
    timer = 0
    if (!hubo) return
    const msg = frase(nombre(), nuevos, quitados)
    nuevos = quitados = 0
    hubo = false
    ultimo = ahora()
    anuncia(msg)
  }

  const programa = () => {
    clearTimeout(timer)
    const espera = Math.max(antirrebote, ultimo + entreAvisos - ahora())
    timer = setTimeout(emite, espera)
  }

  // htmx:beforeRequest: solo las peticiones del flujo vivo (marcadas con data-vivo-sse), no las que inicia la persona.
  const antes = (e) => {
    const el = e.detail && e.detail.elt
    if (!el || !el.matches || !el.matches('[data-vivo-sse]')) return
    const r = region(el)
    if (r) guardadas.set(el, huella(r))
  }

  // htmx:afterSettle: compara con la huella guardada.
  const despues = (e) => {
    const el = e.detail?.requestConfig?.elt || e.detail?.elt // al asentarse, detail.elt es el destino
    if (!el || !guardadas.has(el)) return
    const previa = guardadas.get(el)
    guardadas.delete(el)
    const r = region(el)
    if (!r) return
    const d = diferencia(previa, huella(r))
    if (!d.nuevos && !d.quitados) return
    nuevos += d.nuevos
    quitados += d.quitados
    hubo = true
    programa()
  }

  return { antes, despues, pendiente: () => hubo }
}

const v =
  typeof document !== 'undefined' && typeof window !== 'undefined' && window.EventSource
    ? creaVivo({
        doc: document,
        EventSource: window.EventSource,
        Evento: window.CustomEvent,
        setTimeout: window.setTimeout.bind(window),
        clearTimeout: window.clearTimeout.bind(window),
      })
    : null

const an =
  v && typeof window !== 'undefined'
    ? creaAnuncios({
        doc: document,
        anuncia: (m) => window.jighub && window.jighub.anuncia && window.jighub.anuncia(m),
        setTimeout: window.setTimeout.bind(window),
        clearTimeout: window.clearTimeout.bind(window),
      })
    : null

if (v) {
  document.addEventListener('htmx:beforeRequest', an.antes)
  document.addEventListener('htmx:afterSettle', an.despues)
  document.addEventListener('htmx:load', v.conecta)
  document.addEventListener('htmx:afterSettle', v.conecta)
  document.addEventListener('htmx:beforeRequest', v.filtra)
  document.addEventListener('visibilitychange', v.alVolver)
  document.addEventListener('toggle', v.alAlternar, true)
}

export const montar = () => v && v.conecta()
export const desmontar = () => v && v.conecta()
