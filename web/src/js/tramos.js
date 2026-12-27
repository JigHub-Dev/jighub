// Los tramos de un archivo largo: cada uno llega como texto plano y se colorea al acercarse. No pasa por htmx: con cientos de
// filas, limpiar y preparar cada elemento costaba más que pintarlas. shell.js descarga este guion solo donde hay tramos.

import { abre, abreTodo, filaDe, lineas, numera } from './llanas.js'

const pide = new WeakSet()

// cambia pone un trozo pintado donde estaba el plano y le pasa lo que ya tenía: la selección y el plegado (plegado.js).
const cambia = (viejo, nuevo) => {
  const viejas = viejo.querySelectorAll('.f')
  const nuevas = nuevo.querySelectorAll('.f')
  // Un bloque sin abrir (llanas.js) no tiene filas, pero sí los bloques plegables que le apuntó plegado.js.
  if (viejo.classList.contains('llano')) for (const [k, fin] of viejo.jhFines || []) nuevas[k].dataset.fin = fin
  nuevas.forEach((n, i) => {
    const v = viejas[i]
    if (v?.dataset.fin) {
      n.dataset.fin = v.dataset.fin
      const b = v.querySelector(':scope>.pliegue')
      if (b) n.querySelector(':scope>.l')?.before(b)
    }
    for (const c of ['sel', 'f-plegada', 'f-oculta']) if (v?.classList.contains(c)) n.classList.add(c)
  })
  for (const a of nuevo.querySelectorAll('a.sim')) a.tabIndex = -1
  if (viejo.classList.contains('trozo-plegado')) nuevo.classList.add('trozo-plegado')
  nuevo.hidden = viejo.hidden
  const foco = viejo.contains(document.activeElement) && document.activeElement.closest('.f')?.id
  viejo.replaceWith(nuevo)
  if (foco) document.querySelector(`#${foco} > .n`)?.focus({ preventScroll: true })
}

const libre = () => new Promise((ok) => (window.requestIdleCallback ? requestIdleCallback(ok, { timeout: 100 }) : setTimeout(ok, 16)))
const lejos = (t) => {
  const { top, bottom } = t.getBoundingClientRect()
  return Math.max(top - innerHeight, -bottom, 0)
}

// pon pinta el tramo trozo a trozo, en ratos libres y empezando por lo que se ve: de golpe paraba la página.
export const pon = async (tramo, nuevo, cede = libre) => {
  const url = tramo.dataset.tramo
  const viejos = [...tramo.children]
  const nuevos = [...nuevo.children]
  if (nuevos.length !== viejos.length) return
  const cola = viejos.map((v, i) => [lejos(v), i]).sort((a, b) => a[0] - b[0])
  let plegados = false
  for (const [, i] of cola) {
    await cede()
    // Mientras tanto, la página pudo cambiar.
    if (!tramo.isConnected || tramo.dataset.tramo !== url) return
    plegados ||= !!viejos[i].querySelector('.f-plegada, .f-oculta')
    cambia(viejos[i], nuevos[i])
  }
  delete tramo.dataset.tramo
  // detail: hay bloques plegados que volver a esconder.
  document.dispatchEvent(new CustomEvent('jh:tramo', { detail: plegados }))
}

const pinta = async (tramo) => {
  const url = tramo.dataset.tramo
  const r = await fetch(url, { headers: { 'HX-Request': 'true' } })
  // Solo una página de jighub se pinta (como paginas.js): si contesta otra cosa, el texto se queda como está.
  if (!r.ok || !/^\s*text\/html\s*(;|$)/i.test(r.headers.get('Content-Type'))) return
  const nuevo = new DOMParser().parseFromString(await r.text(), 'text/html').body.firstElementChild
  if (nuevo?.matches('.tramo')) await pon(tramo, nuevo)
  if (!tramo.dataset.tramo) vigia.unobserve(tramo)
}

const vigia = new IntersectionObserver(
  (es) => {
    for (const { isIntersecting, target } of es) {
      if (!isIntersecting || pide.has(target) || !target.dataset.tramo) continue
      pide.add(target)
      pinta(target)
        .catch(() => {})
        .finally(() => pide.delete(target))
    }
  },
  { rootMargin: '600px 0px', scrollMargin: '600px 0px' },
)
// Con líneas ajustadas cada número va con su fila: la columna de un bloque sin abrir no puede seguirlas.
const ajusta = () => {
  if (document.documentElement?.dataset.ajuste !== 'si' || !document.querySelector('.llano')) return
  abreTodo()
  // Las filas de arriba crecieron: la elegida vuelve a la vista.
  document.querySelector('.f.sel')?.scrollIntoView({ block: 'center' })
}
if (globalThis.MutationObserver) new MutationObserver(ajusta).observe(document.documentElement, { attributeFilter: ['data-ajuste'] })
const mira = () => {
  for (const t of document.querySelectorAll('.tramo[data-tramo]')) vigia.observe(t)
  numera()
  ajusta()
}
mira()
document.addEventListener('htmx:afterSettle', mira)

// Lo que piden codigo.js, plegado.js, cabecera-fija.js y porque.js.
if (globalThis.jighub) Object.assign(globalThis.jighub, { abre, abreTodo, filaDe, lineas })
// Quien abrió con #L antes de que llegara este guion: codigo.js vuelve a aplicarla y ahora la fila se puede armar.
if (globalThis.location?.hash.startsWith('#L')) dispatchEvent(new HashChangeEvent('hashchange'))

// Los enlaces de un tramo pintado aún no saben nada de htmx: se preparan cuando alguien va a usarlos.
const prepara = (e) => {
  const a = e.target.closest?.('.tramo a[href]:not(.n)')
  if (a) window.htmx?.process(a)
}
document.addEventListener('pointerover', prepara, { passive: true })
document.addEventListener('focusin', prepara)
