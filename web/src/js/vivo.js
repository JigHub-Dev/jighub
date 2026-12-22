// Conversación en vivo.
//
// La conexión SSE y el refresco son de la isla vivo-sse (la misma de Enjambre y Para mirar): el sondeo oculto de
// `liveRegion` (data-vivo-pagina) vuelve a pedir la página y funde solo #cambio-vivo. Aquí queda lo propio de una
// conversación:
//  - Si la persona está escribiendo (un campo editado, un desplegable abierto, el foco en un campo), la petición se cancela y
//    aparece el aviso [data-vivo-aviso] con «Actualizar», que la fuerza. Lo escrito se guarda antes y se repone después.
//  - Una sugerencia que cambió no se funde bajo quien la lee: sale el mismo aviso.
//  - Tras cada refresco avisa a las islas con el evento `jighub:vivo` en window (el diff vuelve a pedir sus hilos).
const $ = (s, r = document) => r.querySelector(s)
const region = () => document.getElementById('cambio-vivo')

const ocupado = (reg) => {
  const a = document.activeElement
  if (a && reg.contains(a) && a.matches('input:not([type=hidden]),textarea,select')) return true
  for (const t of reg.querySelectorAll('textarea')) if (t.value !== t.defaultValue && t.value.trim()) return true
  return !!reg.querySelector('details[open]')
}

// Lo que se vio y la actualización no fundió porque ya es otra cosa (visto.js): el aviso se queda hasta «Actualizar».
const cambiado = () => !!region()?.querySelector('[data-cambio]')

const aviso = (ver) => {
  const a = $('[data-vivo-aviso]')
  // Mostrar un role=status que ya tenía su texto a menudo no se anuncia.
  if (a && a.hidden && ver) window.jighub?.anuncia('Hay novedades. Botón Actualizar arriba.')
  if (a) a.hidden = !ver
}

let guardados = null // id -> texto editado, de la región que se va a reemplazar

document.addEventListener('htmx:beforeRequest', (e) => {
  const el = e.target
  if (!el || !el.matches || !el.matches('[data-vivo-pagina]')) return
  const reg = region()
  if (!reg) return
  const t = e.detail && e.detail.requestConfig && e.detail.requestConfig.triggeringEvent
  const forzar = !!(t && t.detail && t.detail.forzar)
  if (!forzar && ocupado(reg)) {
    e.preventDefault()
    aviso(true)
    return
  }
  aviso(!forzar && cambiado())
  guardados = new Map()
  // Con el texto va su revisión base: si la de la página nueva la sustituyera, guardar pisaría un cambio ajeno sin avisar.
  for (const t of reg.querySelectorAll('textarea[id]'))
    if (t.value !== t.defaultValue) guardados.set(t.id, { v: t.value, base: t.form?.querySelector('input[name=base]')?.value })
})

// El refresco pide el mismo tramo de la conversación que se está leyendo, no el de partida.
document.addEventListener('htmx:configRequest', (e) => {
  if (!e.detail?.elt?.matches?.('[data-vivo-pagina]')) return
  const q = new URLSearchParams(location.search)
  for (const p of ['tras', 'hilo', 'desde', 'comentario', 'rtras', 'revision']) if (q.has(p)) e.detail.parameters[p] = q.get(p)
})

document.addEventListener('htmx:afterSettle', (e) => {
  const reg = region()
  if (!reg || !e.detail || !e.detail.elt || e.detail.elt.id !== 'cambio-vivo') return
  if (guardados) for (const [id, { v, base }] of guardados) {
    const t = document.getElementById(id)
    if (!t) continue
    if (t.value !== v) t.value = v
    t.closest('details')?.setAttribute('open', '') // que se vea lo que se conservó
    const b = base !== undefined && t.form?.querySelector('input[name=base]')
    if (b) b.value = base
  }
  guardados = null
  aviso(cambiado())
  window.dispatchEvent(new CustomEvent('jighub:vivo', { detail: { tipo: 'conversacion' } }))
})

document.addEventListener('click', (e) => {
  if (!e.target.closest || !e.target.closest('[data-vivo-actualizar]')) return
  // Pedirlo es querer ver lo nuevo: se suelta lo que se había conservado.
  for (const n of region()?.querySelectorAll('[data-cambio]') || []) delete n.dataset.visto
  const p = $('[data-vivo-pagina]')
  if (p) p.dispatchEvent(new CustomEvent('vivo', { detail: { forzar: true } }))
})
