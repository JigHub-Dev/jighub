// Navegar con hx-boost no recarga: el <body> se funde sobre la página anterior. Lo de la página que se va no puede seguir
// escribiendo en la nueva, y aquí se cortan los dos caminos por los que lo hacía:
//  1. Una petición en vuelo (sondeo o refresco por SSE) responde después de navegar y pinta sobre el mismo selector: al fundir
//     el <body> se abortan las lecturas de la página anterior.
//  2. El morph conservaba el elemento que sondea, con la URL y el flujo de la página anterior, y seguía pidiendo lo de otro
//     proyecto para siempre: una isla montada solo se conserva si la nueva es la misma isla con la misma fuente.

// Lo usa morph.js: verdadero si el nodo viejo es una isla montada que el nuevo repite tal cual (nombre, data-src y hx-get). Solo
// una isla con fuente (data-src o hx-get) es dueña de su DOM; las demás mejoran HTML del servidor, que hay que repintar.
// `vivo-sse` no es dueña de nada: su hx-get trae HTML del servidor para repintar lo que se ve.
// Tampoco la que aún no pidió lo suyo (data-pide, el árbol en pantallas estrechas): vale la de la página nueva.
export const conservaIsla = (viejo, nuevo) =>
  Boolean(viejo.dataset && viejo.dataset.montada && nuevo.dataset) &&
  !viejo.querySelector?.('[data-pide]') &&
  (nuevo.dataset.src !== undefined || nuevo.getAttribute('hx-get') !== null) &&
  nuevo.dataset.island === viejo.dataset.island &&
  nuevo.dataset.island !== 'vivo-sse' &&
  nuevo.dataset.src === viejo.dataset.src &&
  nuevo.getAttribute('hx-get') === viejo.getAttribute('hx-get')

// El morph puede reutilizar el elemento que sondea para otra cosa de la página nueva. htmx solo vuelve a mirar los elementos que
// aún traen atributos hx-, así que el temporizador y los oyentes viejos seguían vivos: pedían la URL anterior y, sin hx-target,
// pintaban la respuesta dentro de ese elemento. htmx.process ve que los atributos cambiaron y los suelta.
export const sueltaPeticiones = (nodo, htmx) => {
  if (nodo['htmx-internal-data']?.path !== undefined) htmx.process(nodo)
}

export function creaNavegacion(doc) {
  let pagina = 0 // sube en cada cambio de página
  const pedidaEn = new WeakMap() // xhr -> página desde la que salió
  const enVuelo = new Set() // lecturas htmx de la página actual que no son navegaciones
  const corta = () => {
    pagina++
    for (const xhr of enVuelo) xhr.abort()
    enVuelo.clear()
  }
  return {
    // htmx:beforeSend (ya no se puede cancelar: lo que llega aquí sale a la red).
    enviada(e) {
      const { xhr, target, requestConfig } = e.detail
      if (target === doc.body || !requestConfig || requestConfig.verb !== 'get') return
      pedidaEn.set(xhr, pagina)
      enVuelo.add(xhr)
      xhr.addEventListener('loadend', () => enVuelo.delete(xhr))
    },
    // htmx:beforeSwap: el que reemplaza el <body> es el cambio de página. Una lectura de otra página, de un elemento que ya no
    // está o cuyo destino dejó de ser el que pidió no se pinta.
    cambia(e) {
      const { xhr, target, shouldSwap, requestConfig } = e.detail
      if (target === doc.body) {
        if (shouldSwap) corta()
        return
      }
      if (!pedidaEn.has(xhr)) return
      const elt = requestConfig.elt
      const sel = elt?.getAttribute?.('hx-target')
      if (pedidaEn.get(xhr) !== pagina || elt?.isConnected === false || (sel?.startsWith('#') && target.id !== sel.slice(1))) {
        e.detail.shouldSwap = false
      }
    },
    corta,
    pendientes: () => enVuelo.size,
  }
}

// Un formulario que vuelve a la misma pantalla puede quitar el botón pulsado («Reabrir», «Aceptar»): el foco cae al <body> y
// quien usa teclado o lector de pantalla se queda sin sitio. Las lecturas (sondeos y refrescos) no mueven el foco.
export function devuelveFoco(e, doc) {
  const verbo = e.detail?.requestConfig?.verb
  if (!verbo || verbo === 'get' || doc.activeElement !== doc.body) return
  doc.getElementById('contenido')?.focus({ preventScroll: true })
}

// Tras un formulario rechazado el foco va al primer campo con error, o al resumen, para que el lector de pantalla lo diga.
// Quien ya está en un campo con error se queda.
export function enfocaError(doc) {
  if (doc.activeElement?.getAttribute?.('aria-invalid') === 'true') return
  const el = doc.querySelector('[aria-invalid="true"]') || doc.querySelector('.form-errores')
  if (!el) return
  if (el.tabIndex < 0) el.tabIndex = -1
  el.focus()
}

// Solo el 422 de un envío: las vistas previas salen de un botón y los sondeos no nacen de un formulario.
export function errorTrasEnvio(e, doc) {
  if (e.detail?.xhr?.status === 422 && e.detail.requestConfig?.triggeringEvent?.type === 'submit') enfocaError(doc)
}

if (typeof document !== 'undefined') {
  document.addEventListener('htmx:afterSettle', (e) => devuelveFoco(e, document))
  const n = creaNavegacion(document)
  document.addEventListener('htmx:beforeSend', n.enviada)
  document.addEventListener('htmx:beforeSwap', n.cambia)
  addEventListener('popstate', n.corta) // atrás y adelante (antes de que htmx pida la página)
}
