// Código: selección de líneas (#L10 y #L10-L20), la tecla «y», conmutador de autoría y resaltado del bloque de un cambio. Los
// botones de copiar son de shell.js. Se carga solo en las pantallas con código (MODULOS en shell.js).
// Todo se engancha al documento (delegación), así sobrevive a los intercambios de htmx.
import { abreHoja, cierraHoja } from './hoja-autoria.js'

const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const H = document.documentElement
const enCampo = (t) => t && t.closest && t.closest('input,textarea,select,[contenteditable],dialog')
const toast = (m, t) => (window.jighub && window.jighub.toast ? window.jighub.toast(m, t) : 0)

let ancla = 0 // línea del último clic, para extender con Mayús

// ---------- selección de líneas ----------
const lee = (hash) => {
  const m = /^#L(\d+)(?:-L?(\d+))?$/.exec(hash || '')
  if (!m) return null
  const a = +m[1]
  const b = m[2] ? +m[2] : a
  return a <= b ? [a, b] : [b, a]
}
const marca = (rango, desplaza) => {
  for (const f of $$('.f.sel')) f.classList.remove('sel')
  if (!rango) return
  const [a, b] = rango
  for (let i = a; i <= b; i++) {
    const f = document.getElementById('L' + i)
    if (!f) break
    f.classList.add('sel')
  }
  const primera = document.getElementById('L' + a)
  if (desplaza && primera) primera.scrollIntoView({ block: 'center' })
}
const aplica = (desplaza) => marca(lee(location.hash), desplaza)
const pon = (a, b) => {
  const h = a === b ? `#L${a}` : `#L${a}-L${b}`
  history.replaceState(null, '', location.pathname + location.search + h)
  marca([a, b], false)
}

// ---------- autoría ----------
const guardada = () => {
  try {
    return localStorage.getItem('jighub_autoria')
  } catch {
    return null
  }
}
const pintaAutoria = () => {
  const oculta = guardada() === '0'
  if (oculta) H.dataset.autoriaVista = 'oculta'
  else H.removeAttribute('data-autoria-vista')
  for (const b of $$('[data-autoria-conmutar]')) b.setAttribute('aria-pressed', String(!oculta))
}

// ---------- quién escribió la línea tocada (pantallas estrechas, sin columna) ----------
const muestraAutoria = (fila, conTeclado) => {
  cierraHoja()
  const v = fila.closest('.vista-codigo')
  if (!v || !getComputedStyle(v).getPropertyValue('--autoria-al-tocar').trim()) return
  // Los datos van en la primera línea del bloque (y al empezar cada trozo): se busca hacia arriba la del mismo cambio.
  let cab = fila
  while (cab && !$('.bl-n', cab) && cab.previousElementSibling?.dataset.tx === fila.dataset.tx) cab = cab.previousElementSibling
  const bl = cab && $('.bl', cab)
  if (!bl || !$('.bl-n', bl)) return
  const crea = (tag, clase) => Object.assign(document.createElement(tag), { className: clase })
  const { panel, cerrar } = abreHoja(fila.id.slice(1), (devuelve) => devuelve && $('.n', fila)?.focus({ preventScroll: true }))
  const quien = crea('div', 'autoria-linea-quien')
  for (const s of ['.bl-n', '.bl-ag', 'time', '.bl-prev']) {
    const el = $(s, bl)
    if (el) quien.append(el.cloneNode(true))
  }
  panel.append(quien)
  const motivo = $('.bl-mo', bl)
  if (motivo) panel.append(motivo.cloneNode(true))
  // La hoja no debe tapar la línea tocada.
  fila.style.scrollMarginBottom = `${panel.offsetHeight}px`
  fila.scrollIntoView({ block: 'nearest' })
  if (conTeclado) cerrar.focus({ preventScroll: true })
}

// ---------- bloque de un cambio ----------
let txResaltado = ''
const resalta = (fila) => {
  const tx = fila ? fila.dataset.tx : ''
  if (tx === txResaltado) return
  txResaltado = tx
  for (const f of $$('.f.bh')) f.classList.remove('bh')
  if (!tx) return
  for (const f of $$(`.f[data-tx="${tx}"]`)) f.classList.add('bh')
}

document.addEventListener('click', (e) => {
  const t = e.target
  const n = t.closest && t.closest('.f > .n')
  if (n) {
    e.preventDefault()
    const l = +n.dataset.n
    if (e.shiftKey && ancla) pon(Math.min(ancla, l), Math.max(ancla, l))
    else {
      ancla = l
      pon(l, l)
    }
    muestraAutoria(n.parentElement, e.detail === 0)
    return
  }
  const texto = t.closest && t.closest('.vista-codigo .f > .l')
  if (texto && !t.closest('a, button') && getSelection().isCollapsed) {
    muestraAutoria(texto.parentElement, false)
    return
  }
  const au = t.closest && t.closest('[data-autoria-conmutar]')
  if (au) {
    try {
      localStorage.setItem('jighub_autoria', guardada() === '0' ? '1' : '0')
    } catch {}
    pintaAutoria()
  }
})

document.addEventListener('mouseover', (e) => {
  const f = e.target.closest && e.target.closest('.f[data-tx]')
  if (f && f.dataset.tx) resalta(f)
})
document.addEventListener('mouseout', (e) => {
  const a = e.relatedTarget
  if (!a || !a.closest || !a.closest('.codigo')) resalta(null)
})

// y: fija la dirección a la permanente (con @N) sin recargar, como en GitHub
document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || enCampo(e.target)) return
  if (e.key === 'y' && (!window.jighub || !window.jighub.atajos || window.jighub.atajos())) {
    const v = $('#vista-codigo[data-perma]')
    const base = v ? v.dataset.perma : ''
    if (base) {
      history.replaceState(null, '', base + (location.hash || ''))
      toast('Dirección fijada al @N de esta vista', 'ok')
    }
  }
})

// La autoría reemplaza la vista entera al llegar: el foco vuelve al número de la misma línea (o al código). No sirve el morph:
// conservaría el nodo que sondea y «load» no se volvería a disparar.
let focoCodigo = ''
document.addEventListener('htmx:beforeSwap', (e) => {
  const v = e.detail.target
  if (v?.id !== 'vista-codigo') return
  const a = document.activeElement
  focoCodigo = v.contains(a) ? (a.closest('.f') ? `#${a.closest('.f').id} > .n` : '#vista-codigo .codigo') : ''
})
document.addEventListener('htmx:afterSettle', () => {
  if (!focoCodigo) return
  const s = focoCodigo
  focoCodigo = ''
  $(s)?.focus({ preventScroll: true })
})

window.addEventListener('hashchange', () => aplica(true))
document.addEventListener('htmx:afterSettle', (e) => {
  txResaltado = ''
  pintaAutoria()
  // Salta a la línea de la dirección solo si lo cambiado trae el código: abrir una carpeta del árbol no mueve la lectura.
  aplica(!!(e.target.closest?.('#vista-codigo') || e.target.querySelector?.('.codigo')))
})
const arranque = () => {
  pintaAutoria()
  aplica(true)
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', arranque)
else arranque()
