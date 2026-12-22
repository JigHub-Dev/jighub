// Símbolos: panel del archivo (esquema), clic en un nombre (definiciones y referencias) y el atajo «.» para elegir los nombres de una línea.
// El servidor marca como enlaces los nombres con definición (<a class="sim">) y entrega el contenido del panel ya armado (fragmentos HTML de
// /simbolos/archivo, /simbolos/definiciones y /simbolos/referencias). Aquí solo se abre, se pide, se filtra y se maneja el foco.
// Es una isla sin Preact: el shell la descarga cuando la página trae un panel de símbolos (data-island="simbolos"). Sin ella, los nombres siguen
// siendo enlaces a la página de símbolos. Los manejadores van en el documento (delegación) y se instalan una sola vez.

const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const enCampo = (t) => t && t.closest && t.closest('input,textarea,select,[contenteditable]')
const toast = (m, t) => (window.jighub && window.jighub.toast ? window.jighub.toast(m, t) : 0)
const panel = () => document.getElementById('panel-sim')
const movil = () => matchMedia('(max-width: 700px)').matches

let volver = null // lo que tenía el foco al abrir el panel
let pedido = 0 // número de la última petición: las respuestas viejas se descartan
let modo = '' // esquema | nombre | linea

const abre = (p) => {
  if (!p.open) {
    volver = document.activeElement
    p.show()
  }
}
const cierra = () => {
  const p = panel()
  if (!p || !p.open) return
  p.close()
  modo = ''
  pedido++
  if (volver && volver.isConnected) volver.focus({ preventScroll: true })
  volver = null
}
const titulo = (p, t) => {
  $('#panel-sim-t', p).textContent = t
}
const ponCuerpo = (p, html) => {
  const c = $('[data-sim-cuerpo]', p)
  c.innerHTML = html
  const raiz = c.firstElementChild
  titulo(p, (raiz && raiz.dataset.titulo) || 'Símbolos')
  p.removeAttribute('aria-busy')
  return c
}
const carga = async (url) => {
  const r = await fetch(url, { credentials: 'same-origin', headers: { Accept: 'text/html' } })
  if (!r.ok || !r.headers.get('Content-Type')?.startsWith('text/html')) throw new Error(String(r.status)) // nunca pintar otra cosa
  return r.text()
}
const espera = (p, texto) => {
  p.setAttribute('aria-busy', 'true')
  $('[data-sim-cuerpo]', p).innerHTML = `<p class="sim-nota" role="status">${texto}</p>`
}
const fallo = (p) => {
  p.removeAttribute('aria-busy')
  $('[data-sim-cuerpo]', p).innerHTML = '<p class="sim-nota" role="alert">No se pudo cargar. Reintenta en unos segundos.</p>'
}

// ---------- esquema del archivo ----------
const muestraEsquema = async () => {
  const p = panel()
  if (!p) return
  abre(p)
  modo = 'esquema'
  const n = ++pedido
  titulo(p, 'Símbolos')
  espera(p, 'Leyendo los símbolos del archivo…')
  try {
    const html = await carga(p.dataset.esquema)
    if (n !== pedido) return
    const c = ponCuerpo(p, html)
    const f = $('[data-sim-filtro]', c)
    if (f) f.focus({ preventScroll: true })
    else $('#panel-sim-t', p).focus({ preventScroll: true })
  } catch {
    if (n === pedido) fallo(p)
  }
}

const filtra = (campo) => {
  const c = campo.closest('[data-sim-esquema]')
  const terminos = campo.value.toLowerCase().split(/\s+/).filter(Boolean)
  let vistos = 0
  const filas = $$('[data-sim-lista] > li', c)
  for (const li of filas) {
    const ok = terminos.every((t) => li.dataset.buscar.toLowerCase().includes(t))
    li.hidden = !ok
    if (ok) vistos++
  }
  const est = $('[data-sim-estado]', c)
  est.textContent = terminos.length ? `${vistos} de ${filas.length} símbolos` : `${filas.length} ${filas.length === 1 ? 'símbolo' : 'símbolos'}`
  $('[data-sim-sin]', c).hidden = vistos > 0
}
const filasVisibles = (c) => $$('[data-sim-lista] > li:not([hidden]) > a', c)

// ---------- definiciones y referencias de un nombre ----------
const muestraNombre = async (nombre) => {
  const p = panel()
  if (!p) return
  abre(p)
  modo = 'nombre'
  const n = ++pedido
  titulo(p, 'Definiciones de ' + nombre)
  espera(p, 'Buscando definiciones…')
  const q = new URLSearchParams({ nombre, en: p.dataset.en, desde: p.dataset.ruta })
  try {
    const html = await carga(`${p.dataset.base}/simbolos/definiciones?${q}`)
    if (n !== pedido) return
    const c = ponCuerpo(p, html)
    $('#panel-sim-t', p).focus({ preventScroll: true })
    const hueco = $('[data-sim-refs]', c)
    if (hueco) {
      try {
        const refs = await carga(hueco.dataset.simRefs)
        if (n === pedido && hueco.isConnected) hueco.innerHTML = refs
      } catch {
        if (n === pedido && hueco.isConnected) hueco.innerHTML = '<p class="sim-nota" role="alert">No se pudieron cargar las referencias.</p>'
      }
    }
  } catch {
    if (n === pedido) fallo(p)
  }
}

// ---------- nombres de una línea (atajo «.») ----------
const filaElegida = () => {
  const a = document.activeElement
  const f = a && a.closest ? a.closest('.f') : null
  return f || $('.f.sel')
}
const nombresDe = (fila) => [...new Set($$('a.sim', fila).map((a) => a.textContent.trim()))]
const muestraLinea = (fila) => {
  const nombres = nombresDe(fila)
  const num = fila.id.slice(1)
  if (!nombres.length) return toast(`La línea ${num} no tiene nombres con definición en el proyecto.`, 'info')
  if (nombres.length === 1) return muestraNombre(nombres[0])
  const p = panel()
  abre(p)
  modo = 'linea'
  pedido++
  const raiz = document.createElement('div')
  raiz.dataset.titulo = `Nombres de la línea ${num}`
  const ul = document.createElement('ul')
  ul.className = 'sim-lista'
  for (const nom of nombres) {
    const li = document.createElement('li')
    const b = document.createElement('button')
    b.type = 'button'
    b.className = 'sim-fila'
    b.dataset.simNombre = nom
    const s = document.createElement('span')
    s.className = 'sim-nombre mono'
    s.textContent = nom
    b.append(s)
    li.append(b)
    ul.append(li)
  }
  raiz.append(ul)
  const c = $('[data-sim-cuerpo]', p)
  c.replaceChildren(raiz)
  titulo(p, raiz.dataset.titulo)
  p.removeAttribute('aria-busy')
  const primero = $('button', c)
  if (primero) primero.focus({ preventScroll: true })
}

// ---------- ir a una línea de este archivo ----------
const iraLinea = (hash) => {
  history.replaceState(null, '', location.pathname + location.search + hash)
  window.dispatchEvent(new HashChangeEvent('hashchange'))
}

// los nombres de un archivo grande no deben ser mil paradas de tabulación: se alcanzan con «.» sobre la línea
const quitaTabs = () => {
  for (const a of $$('.codigo a.sim:not([tabindex])')) a.tabIndex = -1
}

const alClic = (e) => {
  const t = e.target
  if (!t.closest) return
  const abrir = t.closest('[data-sim-abrir]')
  if (abrir) {
    e.preventDefault()
    const p = panel()
    if (p && p.open && modo === 'esquema') cierra()
    else muestraEsquema()
    return
  }
  if (t.closest('[data-sim-cerrar]')) return cierra()
  const nom = t.closest('[data-sim-nombre]')
  if (nom && nom.tagName === 'BUTTON') return muestraNombre(nom.dataset.simNombre)
  const sim = t.closest('a.sim')
  if (sim && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button)) {
    e.preventDefault()
    e.stopPropagation()
    return muestraNombre(sim.textContent.trim())
  }
  // enlaces a una línea del mismo archivo dentro del panel: sin recargar, y en móvil el panel deja ver el código
  const p = panel()
  const enlace = p && t.closest('a[href^="#L"]')
  if (enlace && p.contains(enlace)) {
    e.preventDefault()
    e.stopPropagation()
    iraLinea(enlace.getAttribute('href'))
    if (movil()) cierra()
  }
}

const alInput = (e) => {
  if (e.target.matches && e.target.matches('[data-sim-filtro]')) filtra(e.target)
}

const alTeclado = (e) => {
  if (e.defaultPrevented) return
  const p = panel()
  if (e.key === 'Escape' && p && p.open && !(e.target.closest && e.target.closest('dialog.paleta'))) {
    e.preventDefault()
    return cierra()
  }
  // dentro del esquema: ↓ y ↑ pasan del campo a las filas y entre ellas
  if (p && p.open && p.contains(e.target) && modo === 'esquema' && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
    const filas = filasVisibles(p)
    const campo = $('[data-sim-filtro]', p)
    const i = filas.indexOf(document.activeElement)
    e.preventDefault()
    if (e.key === 'ArrowDown') (filas[i + 1] || filas[i] || filas[0] || campo || p).focus()
    else if (i > 0) filas[i - 1].focus()
    else if (campo) campo.focus()
    return
  }
  if (e.key === 'Enter' && e.target.matches && e.target.matches('[data-sim-filtro]')) {
    const f = filasVisibles(p)[0]
    if (f) (e.preventDefault(), f.click())
    return
  }
  if (e.key === '.' && !e.metaKey && !e.ctrlKey && !e.altKey && !enCampo(e.target)) {
    if (!p || (window.jighub?.atajos && !window.jighub.atajos())) return
    const fila = filaElegida()
    if (!fila) return toast('Elige una línea (clic en su número) y pulsa . para ver sus nombres.', 'info')
    e.preventDefault()
    muestraLinea(fila)
  }
}

let instalado = false
export function montar() {
  if (!instalado) {
    instalado = true
    // en captura: los enlaces están boosteados por htmx, que atiende el clic en el propio <a> antes que cualquier manejador del documento
    document.addEventListener('click', alClic, true)
    document.addEventListener('input', alInput)
    document.addEventListener('keydown', alTeclado)
    document.addEventListener('htmx:afterSettle', quitaTabs)
  }
  quitaTabs()
}
export function desmontar() {}
