// Refrescos que llegan solos.
//
// La conexión SSE y el refresco son de la isla vivo-sse: el sondeo oculto de `liveRegion` (data-vivo-pagina), Enjambre, Para
// mirar y la franja de estado. Aquí está la norma común: ningún refresco automático toca lo que la persona tiene a medias.
//  - A medias es: el foco en un campo, un texto, una opción, una casilla o un desplegable que cambió y no guardó, o algo que
//    tiene abierto. Entonces no se pide, o no se funde si ya venía de camino, y se vuelve a intentar al guardar o cancelar.
//  - En `liveRegion` además sale el aviso [data-vivo-aviso] con «Actualizar», que lo fuerza; lo que está a medias se guarda
//    antes y se repone después.
//  - Una sugerencia que cambió no se funde bajo quien la lee: sale el mismo aviso.
//  - Tras cada refresco de una conversación avisa a las islas con el evento `jighub:vivo` en window (el diff vuelve a pedir
//    sus hilos).
import { avisaBaseVieja } from './base_vieja.js'
import { tx } from './idioma.js'

const $ = (s, r = document) => r.querySelector(s)
const region = () => document.getElementById('cambio-vivo')

const CAMPOS = 'textarea, select, input:not([type=hidden]):not([type=submit]):not([type=button]):not([type=reset]):not([type=image])'

// Los campos que la persona tocó: lo que un script deja puesto al cargar no cuenta.
const tocados = new WeakSet()

const cambiada = (c) => {
  if (c.type === 'radio' || c.type === 'checkbox') return c.checked !== c.defaultChecked
  if (c.type === 'file') return c.files.length > 0
  if (!c.options) return c.value !== c.defaultValue
  const opciones = [...c.options]
  if (c.multiple) return opciones.some((o) => o.selected !== o.defaultSelected)
  return c.selectedIndex !== Math.max(0, opciones.findLastIndex((o) => o.defaultSelected))
}

// Lo que cambió y no se ha guardado. En una isla los campos los lleva ella (Preact no toca el valor de partida): solo su texto.
export const pendientes = (reg, tocado = (c) => tocados.has(c)) =>
  [...reg.querySelectorAll(CAMPOS)].filter((c) => {
    if (c.disabled || !cambiada(c)) return false
    if (c.type === 'textarea' && c.value.trim()) return true
    return tocado(c) && !c.closest('[data-island]')
  })

export const ocupado = (reg, tocado) => {
  const a = document.activeElement
  if (a && reg.contains(a) && a.matches('input:not([type=hidden]),textarea,select')) return true
  return pendientes(reg, tocado).length > 0 || !!reg.querySelector('details[open], dialog[open], :popover-open')
}

// Lo que se vio y la actualización no fundió porque ya es otra cosa (visto.js): el aviso se queda hasta «Actualizar».
const cambiado = () => !!region()?.querySelector('[data-cambio]')

const aviso = (ver) => {
  const a = $('[data-vivo-aviso]')
  // Mostrar un role=status que ya tenía su texto a menudo no se anuncia.
  if (a && a.hidden && ver) window.jighub?.anuncia(tx('There are updates. Update button above.', 'Hay novedades. Botón Actualizar arriba.'))
  if (a) a.hidden = !ver
}

const automatica = (el) => !!el?.matches?.('[data-vivo-sse], [data-vivo-pagina], [hx-trigger*="every "]')
const forzada = (cfg) => !!cfg?.triggeringEvent?.detail?.forzar

// Los refrescos que se dejaron pasar porque había algo a medias.
const esperan = new Set()
const espera = (el) => {
  esperan.add(el)
  if (el.matches('[data-vivo-pagina]')) aviso(true)
}

const claveDe = (c) =>
  c.id || [c.form?.getAttribute('action'), c.name, c.type === 'radio' || c.type === 'checkbox' ? c.value : ''].join('|')
const marcable = (c) => c.type === 'radio' || c.type === 'checkbox'

// Repone en el campo ya actualizado lo que estaba a medias, con la revisión base de cuando se escribió. Salvo en los textos de una
// conversación: el refresco con algo a medias solo lo fuerza «Actualizar», que es haber visto lo nuevo, así que se quedan con la base
// nueva y se dice que al guardar lo reemplazan. Con la vieja, guardar daría 409 para siempre.
export const repone = (c, g, avisa = avisaBaseVieja) => {
  if (marcable(c)) c.checked = g.v
  else c.value = g.v
  const b = g.base !== undefined && c.form?.querySelector('input[name=base]')
  if (!b || b.value === g.base) return
  if (c.matches('textarea[data-enviar-con-cmd]')) avisa(c)
  else b.value = g.base
}

let guardados = null // clave -> lo que estaba a medias en la región que se va a reemplazar

document.addEventListener('htmx:beforeRequest', (e) => {
  const cfg = e.detail?.requestConfig
  const el = cfg?.elt || e.target
  if (!automatica(el)) return
  const reg = e.detail.target || el
  if (!forzada(cfg) && ocupado(reg)) {
    e.preventDefault()
    espera(el)
    return
  }
  if (el.matches('[data-vivo-pagina]')) aviso(!forzada(cfg) && cambiado())
})

// Lo que se empezó con la petición ya de camino tampoco se toca.
document.addEventListener('htmx:beforeSwap', (e) => {
  const cfg = e.detail?.requestConfig
  const el = cfg?.elt
  if (!automatica(el)) return
  const reg = e.detail.target || el
  if (!forzada(cfg) && ocupado(reg)) {
    e.detail.shouldSwap = false
    espera(el)
    return
  }
  if (!el.matches('[data-vivo-pagina]')) return
  // Con el texto va su revisión base: si la de la página nueva la sustituyera, guardar pisaría un cambio ajeno sin avisar.
  guardados = new Map(
    pendientes(reg).map((c) => [claveDe(c), { v: marcable(c) ? c.checked : c.value, base: c.form?.querySelector('input[name=base]')?.value }]),
  )
})

// Al guardar o cancelar se pide lo que quedó esperando.
let tReintento = 0
const reintenta = () => {
  if (!esperan.size) return
  clearTimeout(tReintento)
  tReintento = setTimeout(() => {
    for (const el of esperan) {
      const sel = el.getAttribute('hx-target')
      const reg = !sel || sel === 'this' ? el : document.querySelector(sel)
      if (el.isConnected && reg && ocupado(reg)) continue
      esperan.delete(el)
      if (el.isConnected) el.dispatchEvent(new CustomEvent('vivo'))
    }
  })
}
const toca = (e) => tocados.add(e.target)
document.addEventListener('input', toca, true)
document.addEventListener('change', toca, true)
for (const tipo of ['input', 'change', 'reset', 'focusout', 'toggle', 'close', 'htmx:afterRequest']) document.addEventListener(tipo, reintenta, true)

// El refresco pide el mismo tramo de la conversación que se está leyendo, no el de partida.
document.addEventListener('htmx:configRequest', (e) => {
  if (!e.detail?.elt?.matches?.('[data-vivo-pagina]')) return
  const q = new URLSearchParams(location.search)
  for (const p of ['tras', 'hilo', 'desde', 'comentario', 'rtras', 'revision']) if (q.has(p)) e.detail.parameters[p] = q.get(p)
})

document.addEventListener('htmx:afterSettle', (e) => {
  const reg = region()
  if (!reg || !e.detail || !e.detail.elt || e.detail.elt.id !== 'cambio-vivo') return
  if (guardados) for (const c of reg.querySelectorAll(CAMPOS)) {
    const g = guardados.get(claveDe(c))
    if (!g || c.type === 'file') continue
    repone(c, g)
    tocados.add(c)
    c.closest('details')?.setAttribute('open', '') // que se vea lo que se conservó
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
