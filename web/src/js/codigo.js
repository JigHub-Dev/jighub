// Código: selección de líneas (#L10 y #L10-L20), la tecla «y», conmutador de autoría, resaltado del bloque de un cambio y
// plegado de bloques (plegado.js). Los
// botones de copiar son de shell.js. Se carga solo en las pantallas con código (MODULOS en shell.js).
// Todo se engancha al documento (delegación), así sobrevive a los intercambios de htmx.
import { abreHoja, cierraHoja } from './hoja-autoria.js'
import { tx } from './idioma.js'
import { alterna, pliegaTodo, prepara, recuerda, revela } from './plegado.js'
import { montaEditorconfig } from '../islands/editorconfig.js'
import { destinoCodigo } from './a-codigo.js'

const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const H = document.documentElement
// La fila de la línea n. En un archivo largo puede estar aún en un bloque: tramos.js la arma (llanas.js).
const filaDe = (n) => window.jighub.filaDe?.(n) || document.getElementById('L' + n)
const enCampo = (t) => t?.closest?.('input,textarea,select,[contenteditable],dialog')
const toast = (m, t) => window.jighub.toast(m, t) // shell.js, que es quien descarga este guion

let ancla = 0 // línea del último clic, para extender con Mayús

// ---------- selección de líneas ----------
const lee = (hash) => {
  const m = /^#L(\d+)(?:-L?(\d+))?$/.exec(hash || '')
  if (!m) return null
  const a = +m[1]
  const b = m[2] ? +m[2] : a
  return a <= b ? [a, b] : [b, a]
}
export const conLinea = (href, rango) => href.split('#')[0] + (rango ? `#L${rango[0]}` : '')
// «Copiar líneas», «Historia de las líneas», «Abrir issue» y «Abrir discusión» salen solo con líneas elegidas. El issue y la
// discusión llevan el enlace permanente, no el código.
// Las conversaciones que enlazan este archivo (llegan aparte): se marcan las que tocan lo elegido.
const marcaHabla = (rango) => {
  let toca = 0
  for (const li of $$('[data-habla]')) {
    const [a, b] = li.dataset.habla.split('-').map(Number)
    const si = !!rango && a <= rango[1] && b >= rango[0]
    li.classList.toggle('toca', si)
    if (si) toca++
  }
  const aviso = $('.habla-sel')
  if (!aviso) return
  aviso.hidden = !toca
  aviso.textContent = toca ? tx(`${toca} on the selected lines`, `${toca} sobre las líneas elegidas`) : ''
}
const acciones = (rango) => {
  marcaHabla(rango)
  const hay = !!(rango && filaDe(rango[0]))
  const copia = $('[data-copiar-lineas]')
  if (copia) copia.hidden = !hay
  const historia = $('[data-historia-lineas]')
  if (historia) {
    historia.hidden = !hay
    if (hay) historia.setAttribute('href', `${historia.dataset.historiaLineas}?l=${rango[0]}-${rango[1]}`)
  }
  // «Editar» abre en la primera línea elegida (islands/edicion.js).
  const editar = $('a[data-atajo="e"]')
  if (editar) editar.setAttribute('href', conLinea(editar.getAttribute('href'), rango))
  // «Abrir issue» y «Abrir discusión» llegan al formulario con el enlace escrito.
  for (const boton of $$('[data-issue-lineas]')) {
    boton.hidden = !hay
    if (!hay) continue
    const [a, b] = rango
    const url = location.origin + boton.dataset.issueLineas + (a === b ? `#L${a}` : `#L${a}-L${b}`)
    // Sin un dominio con punto (localhost, una IP) el enlace suelto no se enlaza solo: va entre ángulos.
    const texto = /\.[a-z]+(:\d+)?$/i.test(location.host) ? url : `<${url}>`
    boton.setAttribute('href', boton.getAttribute('href').split('?')[0] + '?cuerpo=' + encodeURIComponent(texto + '\n'))
  }
}
const marca = (rango, desplaza) => {
  for (const f of $$('.f.sel')) f.classList.remove('sel')
  acciones(rango)
  if (!rango) return
  const [a, b] = rango
  // Quien llega a una línea plegada (un enlace, una definición) la ve.
  if (desplaza) revela(a, b)
  for (let i = a; i <= b; i++) {
    const f = filaDe(i)
    if (!f) break
    f.classList.add('sel')
  }
  const primera = document.getElementById('L' + a)
  if (desplaza && primera) primera.scrollIntoView({ block: 'center' })
}
const aplica = (desplaza) => marca(lee(location.hash), desplaza)
// Quien llega a una línea (una definición, un enlace con #L) no se queda en <body>: el foco va a su número.
const enfocaLinea = () => {
  const r = lee(location.hash)
  const a = document.activeElement
  if (r && (a === document.body || a?.id === 'contenido')) document.querySelector(`#L${r[0]} > .n`)?.focus({ preventScroll: true })
}
const pon = (a, b) => {
  const h = a === b ? `#L${a}` : `#L${a}-L${b}`
  history.replaceState(null, '', location.pathname + location.search + h)
  marca([a, b], false)
}

// ---------- ir a línea (botón y tecla «l») ----------
// Devuelve false si la página no trae el código (una imagen, un Markdown visto como documento).
const abreIrLinea = () => {
  const d = $('[data-ir-linea]')
  if (!d || d.open || !$('.codigo .f > .n')) return false
  const campo = $('input', d)
  campo.value = ''
  campo.removeAttribute('aria-invalid')
  $('[data-ir-linea-error]', d).textContent = ''
  d.showModal()
  campo.focus()
  return true
}
const irLinea = (form) => {
  const campo = form.elements.linea
  const m = /^\s*#?L?(\d+)\s*(?:[-:]\s*L?(\d+))?\s*$/i.exec(campo.value)
  if (!m || !+m[1]) {
    campo.setAttribute('aria-invalid', 'true')
    $('[data-ir-linea-error]', form).textContent = tx('Type a line or a range, like 10-30.', 'Escribe una línea o un rango, como 10-30.')
    campo.focus()
    return
  }
  const ultima = +$$('.codigo [data-n]').at(-1).dataset.n
  const pedidas = [+m[1], +(m[2] || m[1])].sort((x, y) => x - y)
  const [a, b] = pedidas.map((n) => Math.min(Math.max(n, 1), ultima))
  form.closest('dialog').close()
  if (pedidas[1] > ultima) toast(tx(`${ultima} lines shown here`, `Aquí se ven ${ultima} líneas`), 'error')
  ancla = a
  revela(a, b)
  pon(a, b)
  const fila = document.getElementById('L' + a)
  if (!fila) return
  fila.scrollIntoView({ block: 'center' })
  $('.n', fila)?.focus({ preventScroll: true })
}
document.addEventListener('submit', (e) => {
  if (!e.target.matches?.('[data-ir-linea-form]')) return
  e.preventDefault()
  irLinea(e.target)
})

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
  while (cab && !cab.classList.contains('f-cab') && cab.previousElementSibling?.dataset.tx === fila.dataset.tx) cab = cab.previousElementSibling
  const bl = cab && $('.bl', cab)
  if (!bl || !$('.bl-n', bl)) return
  const crea = (tag, clase) => Object.assign(document.createElement(tag), { className: clase })
  const { panel, cerrar } = abreHoja(fila.id.slice(1), (devuelve) => devuelve && $('.n', fila)?.focus({ preventScroll: true }))
  const quien = crea('div', 'autoria-linea-quien')
  for (const s of ['.bl-n', '.bl-ag', 'time']) {
    const el = $(s, bl)
    if (el) quien.append(el.cloneNode(true))
  }
  panel.append(quien)
  const motivo = $('.bl-mo', bl)
  if (motivo) panel.append(motivo.cloneNode(true))
  // Sin ratón no hay títulos: «ver antes» y «historia de estas líneas» van con su nombre, y lo apagado dice por qué.
  const acciones = crea('div', 'autoria-linea-acciones')
  for (const marca of $$('.bl-salto', bl)) acciones.append(Object.assign(crea('p', ''), { textContent: `${marca.textContent} ${marca.title}` }))
  for (const el of $$('.bl-prev', bl)) {
    if (el.tagName !== 'A') {
      acciones.append(Object.assign(crea('p', ''), { textContent: el.title }))
      continue
    }
    const a = el.cloneNode(true)
    a.className = 'btn btn-secundario'
    a.removeAttribute('aria-label')
    a.append(el.title)
    acciones.append(a)
  }
  // El botón de la barra queda lejos al bajar por el archivo: aquí se pregunta por la línea tocada.
  const barra = $('[data-porque-abrir]')
  if (barra) {
    const porque = Object.assign(crea('button', 'btn btn-secundario'), { type: 'button', textContent: barra.textContent.trim() })
    porque.addEventListener('click', () => {
      cierraHoja()
      barra.click()
    })
    acciones.append(porque)
  }
  panel.append(acciones)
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
  const pliegue = t.closest?.('.f > .pliegue')
  if (pliegue) return alterna(pliegue)
  if (t.closest?.('[data-plegar-todo]')) {
    toast(pliegaTodo() ? tx('Blocks folded', 'Bloques plegados') : tx('Blocks unfolded', 'Bloques desplegados'), 'ok')
    return
  }
  const n = t.closest?.('.f > .n')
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
  const texto = t.closest?.('.vista-codigo .f > .l')
  if (texto && !t.closest('a, button') && getSelection().isCollapsed) {
    muestraAutoria(texto.parentElement, false)
    return
  }
  if (t.closest?.('[data-ir-linea-abrir]')) {
    abreIrLinea()
    return
  }
  if (t.closest?.('[data-copiar-lineas]')) {
    const texto = $$('.f.sel>.l,.sel.llana').map((l) => l.textContent).join('\n')
    navigator.clipboard?.writeText(texto).then(() => toast(tx('Lines copied', 'Líneas copiadas'), 'ok'), () => toast(tx('Couldn’t copy', 'No se pudo copiar'), 'error'))
    return
  }
  const au = t.closest?.('[data-autoria-conmutar]')
  if (au) {
    try {
      localStorage.setItem('jighub_autoria', guardada() === '0' ? '1' : '0')
    } catch {}
    pintaAutoria()
  }
})

document.addEventListener('mouseover', (e) => {
  const f = e.target.closest?.('.f[data-tx]')
  if (f && f.dataset.tx) resalta(f)
})
document.addEventListener('mouseout', (e) => {
  const a = e.relatedTarget
  if (!a?.closest?.('.codigo')) resalta(null)
})

// l: ir a una línea; b: mostrar u ocultar la autoría
document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.repeat || e.metaKey || e.ctrlKey || e.altKey || enCampo(e.target)) return
  if ((e.key !== 'l' && e.key !== 'b') || !window.jighub.atajos()) return
  if (e.key === 'l') {
    if (abreIrLinea()) e.preventDefault()
    else if (!$('.codigo .f > .n')) {
      // Un documento (Markdown) no tiene líneas: se abre como código y allí se pregunta.
      const codigo = $('.conmutador a[href$="?fuente=1"]')
      if (codigo) {
        e.preventDefault()
        location.assign(codigo.getAttribute('href') + '#ir-linea')
      }
    }
    return
  }
  const autoria = $('[data-autoria-conmutar]')
  if (!autoria) return
  e.preventDefault()
  autoria.click()
  toast(guardada() === '0' ? tx('Authorship hidden', 'Autoría oculta') : tx('Authorship visible', 'Autoría visible'), 'ok')
})

// y: fija la dirección a la permanente (con @N) sin recargar, como en GitHub
document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.metaKey || e.ctrlKey || e.altKey || enCampo(e.target)) return
  if (e.key === 'y' && window.jighub.atajos()) {
    const v = $('#vista-codigo[data-perma]')
    const base = v ? v.dataset.perma : ''
    if (base) {
      history.replaceState(null, '', base + (location.hash || ''))
      toast(tx('Address pinned to @N', 'Dirección fijada al @N'), 'ok')
    }
  }
})

// La autoría reemplaza la vista entera al llegar: el foco vuelve al número de la misma línea (o al código). No sirve el morph:
// conservaría el nodo que sondea y «load» no se volvería a disparar.
let focoCodigo = ''
document.addEventListener('htmx:beforeSwap', (e) => {
  recuerda()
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
  aCodigo()
  tabuladores()
  pintaAutoria()
  // Salta a la línea de la dirección solo si lo cambiado trae el código: abrir una carpeta del árbol no mueve la lectura.
  const trae = !!(e.target.closest?.('#vista-codigo') || e.target.querySelector?.('.codigo'))
  prepara()
  aplica(trae)
  if (trae) enfocaLinea()
})
// El ancho del tabulador, como en GitHub: ?ts=1…8 en la dirección y, si no, el `.editorconfig` del proyecto (editorconfig.js).
const tabuladores = () => {
  const c = $('.codigo[data-ruta]')
  if (!c || c.dataset.ec !== undefined) return
  c.dataset.ec = ''
  const ts = new URLSearchParams(location.search).get('ts')
  if (/^[1-8]$/.test(ts || '')) c.style.tabSize = ts
  else if (c.dataset.editorconfig && c.textContent.includes('\t')) montaEditorconfig(c, { value: c.dataset.ruta, addEventListener() {} }, c.dataset.base, () => {}, new AbortController().signal, JSON.parse(c.dataset.editorconfig))
}
// aCodigo lleva a la vista de código cuando la dirección pide una línea que la vista de ahora no tiene (a-codigo.js).
const aCodigo = () => {
  const to = destinoCodigo(location.hash, !!$('.codigo .f > .n'), $('.conmutador a[href$="?fuente=1"]')?.getAttribute('href'))
  if (to) location.replace(to)
}
const arranque = () => {
  aCodigo()
  tabuladores()
  pintaAutoria()
  prepara()
  aplica(true)
  enfocaLinea()
  if (location.hash === '#ir-linea') {
    history.replaceState(history.state, '', location.pathname + location.search)
    abreIrLinea()
  }
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', arranque)
else arranque()
