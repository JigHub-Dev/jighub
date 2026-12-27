// Atajos de «Avisos»: j y k mueven por la lista; e marca como hecho, s abre «Posponer», g guarda, u marca como no leído, m
// silencia la conversación.
// Cada botón con atajo lo declara en data-tecla. Solo actúan donde hay una bandeja ([data-bandeja]).
const $ = (s) => document.querySelector(s)
const abierto = () => $('[data-posponer][open]')

document.addEventListener('keydown', (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return
  if (window.jighub && window.jighub.atajos && !window.jighub.atajos()) return
  const t = e.target
  if (t instanceof Element && t.closest('input, textarea, select, [contenteditable="true"], dialog[open]')) return
  if (!$('[data-bandeja]')) return
  const k = e.key
  if (k === 'Escape') abierto()?.removeAttribute('open')
  const b = /^\w$/.test(k) && $(`[data-tecla="${k}"]`)
  if (b) { e.preventDefault(); b.focus(); b.click(); return }
  if (k !== 'j' && k !== 'k') return
  // En Inicio las filas plegadas son <summary>: j y k solo llevan el foco, Intro las abre.
  const filas = [...document.querySelectorAll('[data-bandeja] a[data-fila], [data-bandeja] summary[data-fila]')].filter((f) => f.checkVisibility())
  if (!filas.length) return
  const elegida = filas.findIndex((a) => a.getAttribute('aria-current') === 'true')
  const actual = elegida < 0 ? filas.indexOf(document.activeElement) : elegida
  const sig = Math.max(0, Math.min(filas.length - 1, actual + (k === 'j' ? 1 : -1)))
  if (sig !== actual) { e.preventDefault(); filas[sig].focus(); if (filas[sig].hasAttribute('aria-current')) filas[sig].click() }
})

// El menú de posponer se cierra al pulsar fuera. Mientras está abierto la lista no se refresca (shell.js y la isla vivo-sse, que
// guarda la señal para cuando se cierre): el morph lo cerraría.
document.addEventListener('click', (e) => abierto()?.contains(e.target) || abierto()?.removeAttribute('open'))

// En estrecho la vista previa queda debajo de toda la lista: al tocar un aviso se va a ella, y «Volver a la lista» devuelve la
// fila a la altura que tenía, con el foco.
const estrecha = () => matchMedia('(max-width: 860px)').matches
let pendiente = null // fila tocada cuya vista previa aún no llegó
let alturaFila = null

const irAVista = () => {
  const t = $('.bandeja-vista .vista-cab h2')
  if (!t) return
  $('.bandeja-vista').scrollIntoView({ block: 'start' })
  t.focus({ preventScroll: true })
}

document.addEventListener('click', (e) => {
  const fila = e.target.closest?.('[data-bandeja] a[data-fila]')
  if (fila && e.isTrusted && estrecha() && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button)) {
    pendiente = fila.getAttribute('href')
    alturaFila = fila.getBoundingClientRect().top
    return
  }
  if (!e.target.closest?.('.bandeja-volver')) return
  e.preventDefault()
  const actual = $('[data-bandeja] a[data-fila][aria-current="true"]')
  if (!actual) return $('#bandeja-vivo')?.scrollIntoView({ block: 'start' })
  actual.scrollIntoView({ block: 'nearest' })
  if (alturaFila !== null) {
    const caja = $('#contenido')
    const delta = actual.getBoundingClientRect().top - alturaFila
    if (caja && caja.scrollHeight > caja.clientHeight) caja.scrollTop += delta
    else window.scrollBy(0, delta)
  }
  actual.focus({ preventScroll: true })
}, true)

document.addEventListener('htmx:afterSettle', () => {
  if (!pendiente || location.pathname + location.search !== pendiente) return
  pendiente = null
  irAVista()
})

// En estrecho la vista previa está debajo de la lista: las filas que llegan solas («Ver más», el refresco) la empujarían
// mientras se lee. Si es lo que se está mirando, se queda donde estaba.
let topVista = null
const vista = () => $('.bandeja-vista .vista')
document.addEventListener('htmx:beforeSwap', (e) => {
  if (e.detail.target?.id !== 'bandeja-vivo') return
  const v = estrecha() && vista()
  const top = v ? v.getBoundingClientRect().top : innerHeight
  topVista = top < innerHeight && (top < innerHeight / 2 || v.contains(document.activeElement)) ? top : null
})
document.addEventListener('htmx:afterSwap', (e) => {
  if (topVista === null || e.detail.target?.id !== 'bandeja-vivo') return
  const v = vista()
  if (v) $('#contenido').scrollTop += v.getBoundingClientRect().top - topVista
  topVista = null
})

// Enlace directo a un aviso (desde una notificación).
const elegido = new URLSearchParams(location.search).get('n')
if (elegido && elegido !== '-' && estrecha()) irAVista()
