// Proyectos: al perder el permiso, la pestaña se vacía y no queda nada suyo guardado en el navegador.
// La señal es el corte del flujo en vivo (isla vivo-sse): aquí se pregunta a /acceso, y solo se actúa con lo que diga el
// servidor en un 404 con la cabecera Jighub-Acceso. Lo demás (red, reinicio, 503, un 404 del proxy) no toca nada.

const SIN_ACCESO = '/proyectos/sin-acceso'
export const CADA_OCULTA_MS = 30000 // con la pestaña oculta no hay flujo: se pregunta de vez en cuando

// Borradores, ediciones a medias y «Recientes» de ese proyecto: llevan sus nombres y su contenido.
export function olvida(base, almacenes) {
  // Las claves que no empiezan por la ruta: «Varios archivos» (islands/varios.js) y lo escrito en el diff, que va por cuenta
  // (islands/comentarios.jsx).
  const suya = (k) => {
    if (k.startsWith(`jighub:conserva:${base}/`) || k.startsWith(`jighub:borrador:${base}/`)) return true
    if (k.startsWith(`jighub:conserva:varios:${base}:`)) return true
    const resto = k.replace(/^jighub:borrador:diff:[^:]*:[nr]:/, '')
    return resto !== k && (resto.startsWith(`${base}:`) || resto.startsWith(`${base}/`))
  }
  for (const a of almacenes) {
    for (const k of Array.from({ length: a.length }, (_, i) => a.key(i))) {
      if (suya(k)) a.removeItem(k)
      else if (k.startsWith('jighub:recientes:'))
        a.setItem(k, JSON.stringify(JSON.parse(a.getItem(k) || '[]').filter((x) => x.b !== base)))
    }
  }
}

// En casillas y opciones `value` es "on" y `defaultValue` vacío aunque nadie escriba nada (la cabecera trae una, la de los
// atajos): contarlas dejaba la página a la vista después de cerrarse la sesión.
const NO_ES_ESCRITO = new Set(['search', 'checkbox', 'radio', 'hidden', 'submit', 'button'])

export function creaAcceso({ doc, location, fetch, almacenes, setTimeout }) {
  const marca = () => doc.querySelector('main[data-acceso]')
  const tapa = (si) => (doc.documentElement.style.visibility = si ? 'hidden' : '')
  // Algo escrito y sin enviar (una respuesta en un hilo, un formulario a medias): recargar lo perdería.
  const escrito = () =>
    [...doc.querySelectorAll('textarea, input, [data-pendiente]')].some(
      (c) => c.dataset?.pendiente !== undefined || (!NO_ES_ESCRITO.has(c.type) && c.value !== c.defaultValue),
    )
  let mirando = false
  return async function compruebaAcceso() {
    const url = marca()?.dataset.acceso
    if (!url || mirando) return
    mirando = true
    try {
      const r = await fetch(url, { cache: 'no-store', credentials: 'same-origin', redirect: 'manual' })
      const que = r.status === 404 ? r.headers.get('Jighub-Acceso') : null
      if (que === 'perdido') {
        try {
          olvida(url.replace(/\/acceso$/, ''), almacenes())
        } catch {
          /* sin almacenamiento o con datos rotos: la página se quita igual */
        }
      }
      // Con hx-boost se pudo pasar a otra página mientras llegaba la respuesta: esa no se toca.
      if (marca()?.dataset.acceso !== url) return
      if (que === 'perdido') {
        tapa(true)
        location.replace(SIN_ACCESO)
      } else if (que === 'entrar' && !escrito()) {
        tapa(true)
        location.reload()
        setTimeout(() => tapa(false), 5000) // si cancela la recarga (archivos elegidos para subir), recupera la página
      }
    } catch {
      /* sin red no se sabe: se vuelve a preguntar en el corte siguiente */
    } finally {
      mirando = false
    }
  }
}

if (typeof document !== 'undefined') {
  const compruebaAcceso = creaAcceso({
    doc: document,
    location: window.location,
    fetch: (...a) => window.fetch(...a),
    almacenes: () => [localStorage, sessionStorage],
    setTimeout: (f, ms) => window.setTimeout(f, ms),
  })
  const privada = () => document.querySelector('main[data-privado]')
  document.addEventListener('jighub:flujo-cortado', compruebaAcceso)
  document.addEventListener('visibilitychange', () => !document.hidden && privada() && compruebaAcceso())
  window.setInterval(() => document.hidden && privada() && compruebaAcceso(), CADA_OCULTA_MS)
  // Volver atrás puede restaurar la página de memoria sin pedirla, incluso con no-store: se guarda tapada y se pide de nuevo.
  addEventListener('pagehide', (e) => {
    if (e.persisted && privada()) document.documentElement.style.visibility = 'hidden'
  })
  addEventListener('pageshow', (e) => {
    if (e.persisted && document.documentElement.style.visibility === 'hidden') location.reload()
  })
}
