// Árbol de archivos lateral de la vista de carpeta y de archivo. Isla sin Preact: el shell la descarga cuando la página trae el panel
// (data-island="arbol"). El servidor ya pinta la raíz y el camino de la ruta abierta; aquí se añade lo que el HTML solo no hace:
//  - abrir una carpeta pide sus entradas con htmx (/arbol-lateral/[@N/]ruta) y las deja en el panel;
//  - árbol ARIA con teclado: ↑ ↓ ← → Inicio Fin, Intro sigue el enlace, Espacio abre o cierra;
//  - filtro por nombre entre lo ya cargado;
//  - panel plegable (se recuerda) y de ancho ajustable (se recuerda); en móvil, hoja que abre el botón «Archivos».
// Los manejadores van en el documento y se instalan una sola vez: la navegación de htmx no toca el panel mientras apunte al mismo @N
// (web/src/js/morph.js), así que las carpetas abiertas siguen abiertas; después de cada navegación solo se marca la ruta actual.
// En pantallas estrechas el panel llega sin entradas (data-pide): se piden enteras, de una vez, con la página ya cargada y en un
// rato libre (o al empezar el toque en «Archivos»), y se ponen por tandas para no dejar sin responder a quien toca.

import { tx, txn } from '../js/idioma.js'

const H = document.documentElement
const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const CLAVE_ABIERTO = 'jighub_arbol_abierto'
const CLAVE_ANCHO = 'jighub_arbol_ancho'
const MIN = 200
const MAX = 480
const PASO = 16
const MOVIL = '(max-width: 900px)'

const movil = () => matchMedia(MOVIL).matches
const lee = (k) => {
  try {
    return localStorage.getItem(k)
  } catch {
    return null
  }
}
const guarda = (k, v) => {
  try {
    localStorage.setItem(k, v)
  } catch {}
}
const panel = () => $('#arbol-lateral')
const arbol = () => $('[data-arbol]')
const botones = () => $$('[data-arbol-conmutar]')
const principal = () => $('.con-arbol-main')

// ---------- estructura ----------
const itemDe = (el) => el?.closest?.('[role=treeitem]')
const esCarpeta = (li) => li.hasAttribute('aria-expanded')
const grupoDe = (li) => li.querySelector(':scope > .arbol-grupo')
const visible = (li) => !li.closest('[hidden]') && !li.parentElement?.closest('[aria-expanded="false"]')
const visibles = () => $$('[role=treeitem]', arbol()).filter((li) => visible(li) && li.getAttribute('aria-disabled') !== 'true')
const buscaPorRuta = (ruta) => $$('[data-ruta]', arbol()).find((li) => li.dataset.ruta === ruta)

// Un solo elemento del árbol entra en el orden de tabulación (el actual o el primero); los enlaces se alcanzan con las flechas.
const prepara = (raiz) => {
  for (const a of $$('a', raiz)) a.tabIndex = -1
  for (const li of $$('[role=treeitem]', raiz)) if (!li.hasAttribute('tabindex')) li.tabIndex = -1
  const a = arbol()
  if (a && !$('[role=treeitem][tabindex="0"]', a)) {
    const li = $('[aria-current=page]', a) || $('[role=treeitem]', a)
    if (li) li.tabIndex = 0
  }
}
// Desplaza solo la lista del árbol: scrollIntoView movería también la página, porque `main` tiene su propio desplazamiento.
const aLaVista = (li) => {
  const caja = arbol()
  const c = caja.getBoundingClientRect()
  const f = (li.querySelector(':scope > .arbol-fila') || li).getBoundingClientRect()
  if (f.top < c.top) caja.scrollTop += f.top - c.top
  else if (f.bottom > c.bottom) caja.scrollTop += f.bottom - c.bottom
}
const enfoca = (li) => {
  if (!li) return
  for (const x of $$('[role=treeitem][tabindex="0"]', arbol())) x.tabIndex = -1
  li.tabIndex = 0
  li.focus({ preventScroll: true })
  aLaVista(li)
}

// ---------- abrir y cerrar carpetas ----------
const aviso = (texto) => {
  const r = $('[data-arbol-aviso]')
  if (!r) return
  r.textContent = ''
  requestAnimationFrame(() => (r.textContent = texto))
}
const cargando = (grupo) => {
  grupo.textContent = ''
  const c = document.createElement('li')
  c.className = 'arbol-carga'
  c.setAttribute('role', 'none')
  c.textContent = tx('Loading…', 'Cargando…')
  grupo.append(c)
}
// li es la carpeta que falló, o null si es el árbol entero.
const falla = (li, grupo) => {
  li?.setAttribute('aria-expanded', 'true')
  grupo.textContent = ''
  const f = document.createElement('li')
  f.className = 'arbol-error'
  f.setAttribute('role', 'none')
  const t = document.createElement('span')
  t.textContent = tx('Couldn’t load the folder.', 'No se pudo cargar la carpeta.')
  const b = document.createElement('button')
  b.type = 'button'
  b.className = 'btn btn-pequeno'
  b.textContent = tx('Retry', 'Reintentar')
  b.dataset.arbolReintentar = '1'
  f.append(t, b)
  grupo.append(f)
  if (li || abierto()) aviso(li ? tx('Couldn’t load the folder ', 'No se pudo cargar la carpeta ') + li.getAttribute('aria-label') : t.textContent)
}
const abre = async (li) => {
  if (!li || !esCarpeta(li)) return
  if (li.dataset.cargado) return void li.setAttribute('aria-expanded', 'true')
  if (li.dataset.cargando) return
  const grupo = grupoDe(li)
  if (!grupo || !li.dataset.url) return
  li.dataset.cargando = '1'
  li.setAttribute('aria-busy', 'true')
  li.setAttribute('aria-expanded', 'true')
  cargando(grupo)
  try {
    await window.htmx.ajax('GET', li.dataset.url, { target: grupo, swap: 'innerHTML' })
  } catch {}
  delete li.dataset.cargando
  li.removeAttribute('aria-busy')
  // una respuesta buena trae siempre algún elemento del árbol; si no, el servidor falló y htmx no cambió nada
  if (!$('[role=treeitem]', grupo)) return falla(li, grupo)
  li.dataset.cargado = '1'
  prepara(grupo)
  filtra()
}
const cierra = (li) => {
  if (li && esCarpeta(li)) li.setAttribute('aria-expanded', 'false')
}
const alterna = (li) => (li.getAttribute('aria-expanded') === 'true' ? cierra(li) : abre(li))

// ---------- el árbol que no vino ----------
const TANDA = 25 // entradas por tarea: un toque entre dos tandas se atiende enseguida
let turno = 0
let quiere = false // lo abrió la persona: el foco va a la ruta actual al terminar
let pedido // { url, html, corta }: la única petición del panel, adelantada o no
const ocioso = (f) => (window.requestIdleCallback ? requestIdleCallback(f, { timeout: 2000 }) : setTimeout(f, 50))
const descarta = () => {
  pedido?.corta.abort()
  pedido = undefined
}
const pide = (url) => {
  if (pedido?.url === url) return pedido.html
  descarta()
  const corta = new AbortController()
  const mio = (pedido = { url, corta })
  mio.html = fetch(url, { headers: { 'HX-Request': 'true' }, signal: corta.signal })
    .then((r) => (r.ok && !r.redirected && r.headers.get('content-type')?.startsWith('text/html') ? r.text() : null))
    .catch(() => null)
    .then((html) => {
      if (html === null && pedido === mio) pedido = undefined
      return html
    })
  return mio.html
}
// Cada <li> con su carpeta vacía, en el orden del documento: así se ponen (y htmx los prepara) de unos pocos en unos pocos.
const trocea = (desde, hacia, cola = []) => {
  for (const li of [...desde.children]) {
    cola.push([hacia, li])
    const g = grupoDe(li)
    if (g) {
      trocea(g, g, cola)
      g.textContent = ''
    }
  }
  return cola
}
// aPedido: lo abrió la persona. Solo así se reintenta tras un fallo.
const llena = async (aPedido) => {
  const a = arbol()
  if (!a?.dataset.pide) return
  if (aPedido) {
    quiere = true
    delete a.dataset.fallo
  }
  if (a.dataset.cargando || a.dataset.fallo) return
  const mio = String(++turno)
  a.dataset.cargando = mio // al navegar, el panel nuevo llega sin esta marca y lo que venía en camino ya no se pone
  a.setAttribute('aria-busy', 'true')
  cargando(a)
  const html = await pide(a.dataset.pide)
  if (a.dataset.cargando !== mio) return
  const molde = document.createElement('template')
  molde.innerHTML = html ?? ''
  if (!$('[role=treeitem]', molde.content)) {
    delete a.dataset.cargando
    a.removeAttribute('aria-busy')
    a.dataset.fallo = '1'
    return falla(null, a)
  }
  const cola = trocea(molde.content, a)
  a.textContent = ''
  for (let i = 0; i < cola.length; i += TANDA) {
    if (i) await new Promise((ok) => (abierto() ? setTimeout(ok) : ocioso(ok)))
    if (a.dataset.cargando !== mio) return
    for (const [donde, li] of cola.slice(i, i + TANDA)) {
      donde.append(li)
      window.htmx.process(li)
    }
  }
  delete a.dataset.cargando
  delete a.dataset.pide
  a.removeAttribute('aria-busy')
  pedido = undefined
  prepara(a)
  filtra()
  await marca()
  const f = document.activeElement
  if (quiere && abierto() && (f === document.body || f.matches('[data-arbol-conmutar]'))) enfocaActual()
  quiere = false
}
// A la vista se pide ya; oculto, con la página cargada y en un rato libre, salvo con ahorro de datos (entonces, al tocar).
const revisa = () => {
  const a = arbol()
  if (pedido && pedido.url !== a?.dataset.pide) descarta() // cambió de archivo o de @N
  if (!a?.dataset.pide) return
  if (abierto()) return llena()
  if (navigator.connection?.saveData) return
  const ya = () => ocioso(() => llena())
  if (document.readyState === 'complete') ya()
  else addEventListener('load', ya, { once: true })
}

// ---------- ruta actual ----------
// Lee la ruta de la dirección (/org/proy/arbol/[@N/]ruta, /archivo/… o la portada) y la marca; abre lo que haga falta para verla.
let ubicacion = ''
const rutaDeLaPagina = () => {
  const p = panel()
  if (!p) return null
  const base = p.dataset.base
  const path = location.pathname
  let rest = null
  let carpeta = true
  if (path === base || path === base + '/') rest = ''
  else if (path.startsWith(base + '/arbol/')) rest = path.slice(base.length + 7)
  else if (path.startsWith(base + '/archivo/')) {
    rest = path.slice(base.length + 9)
    carpeta = false
  }
  if (rest === null) return null
  try {
    const segs = rest.split('/').filter(Boolean).map(decodeURIComponent)
    if (segs.length && /^@\d+$/.test(segs[0])) segs.shift()
    return { ruta: segs.join('/'), carpeta }
  } catch {
    return null
  }
}
const marca = async () => {
  const u = rutaDeLaPagina()
  if (!u || !arbol()) return
  const clave = u.ruta + '|' + u.carpeta
  for (const li of $$('[aria-current=page]', arbol())) if (!u.ruta || li.dataset.ruta !== u.ruta) li.removeAttribute('aria-current')
  const partes = u.ruta ? u.ruta.split('/') : []
  let acc = ''
  for (let i = 0; i < partes.length - 1; i++) {
    acc = acc ? acc + '/' + partes[i] : partes[i]
    const anc = buscaPorRuta(acc)
    if (!anc) return
    await abre(anc)
  }
  if (!u.ruta) return
  const li = buscaPorRuta(u.ruta)
  if (!li) return
  li.setAttribute('aria-current', 'page')
  if (u.carpeta && clave !== ubicacion) await abre(li)
  ubicacion = clave
  aLaVista(li)
}

// ---------- filtro ----------
const filtra = () => {
  const campo = $('[data-arbol-filtro]')
  const a = arbol()
  if (!campo || !a) return
  const q = campo.value.trim().toLowerCase()
  const lis = $$('[role=treeitem]', a)
  const dentro = new Set()
  let coinciden = 0
  for (let i = lis.length - 1; i >= 0; i--) {
    const li = lis[i]
    const nombre = li.dataset.nombre
    const coincide = q !== '' && nombre !== undefined && nombre.includes(q)
    if (coincide) coinciden++
    const muestra = q === '' || coincide || dentro.has(li)
    li.hidden = !muestra
    if ((coincide || dentro.has(li)) && li.parentElement) {
      const padre = itemDe(li.parentElement)
      if (padre) dentro.add(padre)
    }
    if (esCarpeta(li)) {
      if (q !== '' && dentro.has(li) && li.getAttribute('aria-expanded') === 'false') {
        li.dataset.previo = 'false'
        li.setAttribute('aria-expanded', 'true')
      } else if (q === '' && li.dataset.previo) {
        li.setAttribute('aria-expanded', li.dataset.previo)
        delete li.dataset.previo
      }
    }
  }
  const nota = $('[data-arbol-nota]')
  if (nota) {
    nota.hidden = q === ''
    nota.textContent =
      q === ''
        ? ''
        : coinciden === 0
          ? tx('No open match. Open folders to search.', 'Nada abierto coincide. Abre carpetas.')
          : txn(coinciden, ['%s open match.', '%s open matches.'], ['%s coincidencia abierta.', '%s coincidencias abiertas.'])
  }
  if (q !== '') aviso(coinciden === 0 ? tx('No matches', 'Sin coincidencias') : txn(coinciden, ['%s match', '%s matches'], ['%s coincidencia', '%s coincidencias']))
}

// ---------- panel: plegar (escritorio) y hoja (móvil) ----------
const hojaAbierta = () => !!(panel() && panel().hasAttribute('data-abierto'))
const abierto = () => (movil() ? hojaAbierta() : H.dataset.arbol !== 'cerrado')
const pinta = () => {
  H.dataset.arbolJs = '1'
  for (const b of botones()) if (b.matches('.arbol-conmutar')) b.setAttribute('aria-expanded', String(abierto()))
  const asa = $('[data-arbol-asa]')
  const p = panel()
  if (asa && p && !movil()) asa.setAttribute('aria-valuenow', String(Math.round(p.getBoundingClientRect().width)))
}
const enfocaActual = () => enfoca($('[aria-current=page]', panel()) || visibles()[0])
const abreHoja = () => {
  const p = panel()
  if (!p) return
  p.setAttribute('data-abierto', '1')
  const m = principal()
  if (m) m.inert = true
  pinta()
  if (!arbol().dataset.pide) return enfocaActual()
  $('.arbol-cerrar', p)?.focus()
  llena(true)
}
const cierraHoja = (devuelveFoco) => {
  const p = panel()
  if (!p || !p.hasAttribute('data-abierto')) return
  p.removeAttribute('data-abierto')
  const m = principal()
  if (m) m.inert = false
  pinta()
  if (devuelveFoco) {
    const b = $('.arbol-conmutar')
    if (b) b.focus()
  }
}
const conmuta = () => {
  if (movil()) return hojaAbierta() ? cierraHoja(true) : abreHoja()
  const cerrar = H.dataset.arbol !== 'cerrado'
  if (cerrar) H.dataset.arbol = 'cerrado'
  else H.removeAttribute('data-arbol')
  guarda(CLAVE_ABIERTO, cerrar ? '0' : '1')
  pinta()
  aviso(cerrar ? tx('File tree hidden', 'Árbol de archivos oculto') : tx('File tree visible', 'Árbol de archivos visible'))
  if (cerrar) return
  if (arbol().dataset.pide) llena(true)
  else enfocaActual()
}

// ---------- ancho ----------
const ponAncho = (px, persistir) => {
  const w = Math.max(MIN, Math.min(MAX, Math.round(px)))
  H.style.setProperty('--ancho-arbol', w + 'px')
  const asa = $('[data-arbol-asa]')
  if (asa) asa.setAttribute('aria-valuenow', String(w))
  if (persistir) guarda(CLAVE_ANCHO, String(w))
  return w
}
let arrastre = null

// ---------- eventos ----------
const alClic = (e) => {
  const t = e.target
  if (!t || !t.closest) return
  if (t.closest('[data-arbol-conmutar]')) {
    e.preventDefault()
    return conmuta()
  }
  const rein = t.closest('[data-arbol-reintentar]')
  if (rein) {
    const li = itemDe(rein)
    if (li) {
      delete li.dataset.cargado
      delete li.dataset.cargando
      abre(li)
    } else llena(true)
    return
  }
  const fila = t.closest('.arbol-fila')
  if (!fila || !arbol() || !arbol().contains(fila)) return
  const li = itemDe(fila)
  if (!li || li.getAttribute('aria-disabled') === 'true') return
  if (t.closest('a')) return enfoca(li) // el enlace navega; el foco se queda en el elemento
  enfoca(li)
  if (esCarpeta(li)) alterna(li)
}
const alTecla = (e) => {
  if (e.isComposing || e.keyCode === 229) return
  const t = e.target
  const p = panel()
  if (!t || !p || !p.contains(t)) {
    if (e.key === 'Escape' && hojaAbierta()) cierraHoja(true)
    return
  }
  if (t.closest('[data-arbol-filtro], button, [data-arbol-asa]')) {
    if (e.key === 'Escape' && t.matches('[data-arbol-filtro]') && t.value) {
      t.value = ''
      filtra()
      e.preventDefault()
    } else if (e.key === 'Escape' && hojaAbierta()) cierraHoja(true)
    return
  }
  if (e.metaKey || e.ctrlKey || e.altKey) return
  const li = itemDe(t)
  if (!li || !arbol().contains(li)) return
  const lista = visibles()
  const i = lista.indexOf(li)
  let ok = true
  switch (e.key) {
    case 'ArrowDown':
      enfoca(lista[Math.min(i + 1, lista.length - 1)])
      break
    case 'ArrowUp':
      enfoca(lista[Math.max(i - 1, 0)])
      break
    case 'Home':
      enfoca(lista[0])
      break
    case 'End':
      enfoca(lista[lista.length - 1])
      break
    case 'ArrowRight':
      if (!esCarpeta(li)) break
      if (li.getAttribute('aria-expanded') !== 'true') abre(li)
      else enfoca(visibles().find((x) => x !== li && li.contains(x)))
      break
    case 'ArrowLeft':
      if (esCarpeta(li) && li.getAttribute('aria-expanded') === 'true') cierra(li)
      else enfoca(itemDe(li.parentElement))
      break
    case 'Enter': {
      const enlace = $('.arbol-fila a', li)
      if (enlace) enlace.click()
      break
    }
    case ' ':
      if (esCarpeta(li)) alterna(li)
      else {
        const enlace = $('.arbol-fila a', li)
        if (enlace) enlace.click()
      }
      break
    case 'Escape':
      if (hojaAbierta()) cierraHoja(true)
      else ok = false
      break
    default:
      ok = false
  }
  if (ok) e.preventDefault()
}
// El toque en «Archivos» ya pide lo que no haya llegado, sin esperar al clic.
const alTocar = (e) => {
  const url = arbol()?.dataset.pide
  if (url && e.target.closest?.('[data-arbol-conmutar]')) pide(url)
}
const alEscribir = (e) => {
  if (e.target?.matches?.('[data-arbol-filtro]')) filtra()
}

const alBajar = (e) => {
  const asa = e.target.closest?.('[data-arbol-asa]')
  const p = panel()
  if (!asa || !p || movil()) return
  e.preventDefault()
  arrastre = { x: e.clientX, w: p.getBoundingClientRect().width }
  asa.setPointerCapture(e.pointerId)
  asa.setAttribute('data-arrastrando', '')
}
const alMover = (e) => {
  if (arrastre) ponAncho(arrastre.w + e.clientX - arrastre.x, false)
}
const alSoltar = () => {
  if (!arrastre) return
  arrastre = null
  const asa = $('[data-arbol-asa]')
  if (asa) {
    asa.removeAttribute('data-arrastrando')
    guarda(CLAVE_ANCHO, asa.getAttribute('aria-valuenow'))
  }
}
const alTeclaAsa = (e) => {
  if (!e.target.matches || !e.target.matches('[data-arbol-asa]')) return
  const p = panel()
  if (!p) return
  const actual = p.getBoundingClientRect().width
  const mapa = { ArrowLeft: actual - PASO, ArrowRight: actual + PASO, Home: MIN, End: MAX }
  if (!(e.key in mapa)) return
  e.preventDefault()
  ponAncho(mapa[e.key], true)
}

let instalado = false
let ruta = ''
export function montar() {
  if (!instalado) {
    instalado = true
    document.addEventListener('click', alClic)
    document.addEventListener('keydown', alTecla)
    document.addEventListener('keydown', alTeclaAsa)
    document.addEventListener('input', alEscribir)
    document.addEventListener('pointerdown', alBajar)
    document.addEventListener('pointerdown', alTocar)
    document.addEventListener('pointermove', alMover)
    document.addEventListener('pointerup', alSoltar)
    document.addEventListener('pointercancel', alSoltar)
    document.addEventListener('htmx:afterSettle', () => {
      if (!panel()) return descarta()
      prepara(arbol())
      pinta()
      if (location.pathname !== ruta) {
        ruta = location.pathname
        cierraHoja(false)
        marca()
      }
      revisa()
    })
    matchMedia(MOVIL).addEventListener('change', () => {
      cierraHoja(false)
      pinta()
      revisa() // se ensanchó con el panel vacío: ahora se ve
    })
    addEventListener('pageshow', revisa) // atrás y adelante pueden volver con otro ancho
  }
  ruta = location.pathname
  const w = +lee(CLAVE_ANCHO)
  if (w) ponAncho(w, false)
  if (lee(CLAVE_ABIERTO) === '0') H.dataset.arbol = 'cerrado'
  prepara(arbol())
  pinta()
  marca()
  revisa()
}
export function desmontar() {}
