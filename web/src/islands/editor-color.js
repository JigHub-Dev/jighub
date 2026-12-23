// Color de sintaxis mientras se escribe (docs/diseno/COLOR-EN-EL-EDITOR.md). El color lo calcula el servidor con el resaltador
// de siempre y llega en tramos, como el del diff; aquí se pinta en un <pre> encima del cuadro, que entonces deja su texto
// transparente. Las líneas que no cambiaron conservan su color mientras llega el nuevo.
import { trozos } from '../js/color-diff.js'

export const TOPE_COLOR = 64 * 1024 // el del servidor (code_edicion_color.go)
const ESPERA = 700
const DESCANSO = 60_000

// igualan dice cuántas líneas del principio y del final son las mismas en a y en b, sin contar ninguna dos veces.
export function igualan(a, b) {
  const tope = Math.min(a.length, b.length)
  let p = 0
  while (p < tope && a[p] === b[p]) p++
  let s = 0
  while (s < tope - p && a[a.length - 1 - s] === b[b.length - 1 - s]) s++
  return [p, s]
}

// conserva son los tramos que siguen valiendo al pasar de las líneas antes a las de ahora; las que cambiaron van sin color.
export function conserva(antes, tramos, ahora) {
  const [p, s] = igualan(antes, ahora)
  return [...tramos.slice(0, p), ...Array(ahora.length - p - s).fill(''), ...tramos.slice(antes.length - s)]
}

function linea(texto, hl) {
  const n = document.createElement('span')
  for (const [t, c] of trozos(texto, hl)) {
    if (!c) n.append(t)
    else {
      const s = document.createElement('span')
      s.className = 'hl-' + c
      s.textContent = t
      n.append(s)
    }
  }
  n.append('\n')
  return n
}

export function montaColor(ta, ruta, url, signal) {
  if (typeof ResizeObserver !== 'function' || matchMedia('(forced-colors: active)').matches) return
  const capa = document.createElement('pre')
  capa.className = 'ed-pintado'
  capa.setAttribute('aria-hidden', 'true')
  capa.hidden = true
  const lineas = document.createElement('code')
  capa.append(lineas, '\n\n') // dos de más: las barras de desplazamiento del cuadro
  ta.after(capa)

  let pintadas = [] // las líneas que hay en la capa
  let tramos = [] // y el color de cada una
  let hayColor = false
  let apagado = false
  let espera = 0
  let vuelo = null
  let hasta = 0 // no se pide nada antes de este momento

  const sigue = () => {
    capa.scrollTop = ta.scrollTop
    capa.scrollLeft = ta.scrollLeft
  }
  const quita = () => {
    capa.hidden = true
    ta.classList.remove('ed-concolor')
  }
  // coloca pone la capa justo sobre el cuadro, con su misma letra.
  const coloca = () => {
    const e = getComputedStyle(ta)
    if (!hayColor || e.whiteSpace !== 'pre' || !ta.offsetHeight || ta.value.length > TOPE_COLOR) return quita()
    for (const k of ['font', 'letterSpacing', 'lineHeight', 'tabSize', 'padding']) capa.style[k] = e[k]
    capa.style.borderWidth = e.borderWidth
    capa.style.left = `${ta.offsetLeft}px`
    capa.style.top = `${ta.offsetTop}px`
    capa.style.width = `${ta.clientWidth + parseFloat(e.borderLeftWidth) + parseFloat(e.borderRightWidth)}px`
    capa.style.height = `${ta.clientHeight + parseFloat(e.borderTopWidth) + parseFloat(e.borderBottomWidth)}px`
    capa.hidden = false
    ta.classList.add('ed-concolor')
    sigue()
  }
  // escribe lleva la capa a las líneas y colores dados, rehaciendo solo las que cambian.
  const escribe = (ahora, color) => {
    const [p] = igualan(
      pintadas.map((t, i) => t + '\0' + tramos[i]),
      ahora.map((t, i) => t + '\0' + color[i]),
    )
    const [, s] = igualan(
      pintadas.slice(p).map((t, i) => t + '\0' + tramos[p + i]),
      ahora.slice(p).map((t, i) => t + '\0' + color[p + i]),
    )
    for (let i = pintadas.length - s - p; i > 0; i--) lineas.childNodes[p].remove()
    const nuevas = document.createDocumentFragment()
    for (let i = p; i < ahora.length - s; i++) nuevas.append(linea(ahora[i], color[i]))
    lineas.insertBefore(nuevas, lineas.childNodes[p] || null)
    pintadas = ahora
    tramos = color
  }
  const pide = async () => {
    clearTimeout(espera)
    const nombre = ruta.value.trim()
    const texto = ta.value
    if (apagado || !nombre || !ta.offsetHeight || texto.length > TOPE_COLOR || getComputedStyle(ta).whiteSpace !== 'pre') return
    if (Date.now() < hasta) {
      espera = setTimeout(pide, hasta - Date.now())
      return
    }
    vuelo?.abort()
    vuelo = new AbortController()
    try {
      const r = await fetch(url, {
        method: 'POST',
        headers: { Accept: 'application/json' },
        body: new URLSearchParams({ ruta: nombre, contenido: texto }),
        signal: vuelo.signal,
        redirect: 'error',
      })
      if (r.status === 429 || r.status === 503) hasta = Date.now() + DESCANSO
      if (!r.ok) return
      const j = await r.json()
      apagado = !!j.off
      if (ta.value !== texto) return // ya se escribió más: su respuesta viene detrás
      hayColor = Array.isArray(j.hl)
      if (hayColor) {
        const ahora = texto.split('\n')
        escribe(ahora, ahora.map((_, i) => j.hl[i] || ''))
      }
      coloca()
    } catch {
      // sin conexión o cancelada: queda como estaba
    }
  }
  const cambia = () => {
    if (hayColor && ta.value.length <= TOPE_COLOR) {
      const ahora = ta.value.split('\n')
      escribe(ahora, conserva(pintadas, tramos, ahora))
    }
    coloca()
    clearTimeout(espera)
    espera = setTimeout(pide, ESPERA)
  }

  ta.addEventListener('input', cambia, { signal })
  ta.addEventListener('scroll', sigue, { signal })
  // Por si algo cambió el texto o el ajuste de línea sin avisar con «input».
  for (const nombre of ['focus', 'keyup', 'click'])
    ta.addEventListener(nombre, () => (hayColor && ta.value !== pintadas.join('\n') ? cambia() : coloca()), { signal })
  ruta.addEventListener(
    'change',
    () => {
      hayColor = false
      quita()
      pide()
    },
    { signal },
  )
  const mira = new ResizeObserver(() => requestAnimationFrame(() => (hayColor ? coloca() : pide())))
  mira.observe(ta)
  signal.addEventListener('abort', () => {
    mira.disconnect()
    clearTimeout(espera)
    vuelo?.abort()
    quita()
    capa.remove()
  })
}
