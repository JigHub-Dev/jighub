// Encabezado fijo: al desplazarse por un archivo, la primera fila de la caja enseña la línea que abre la función o el tipo de lo
// que se está leyendo. Dónde empiezan viene del servidor (data-ambitos, de los símbolos ya indexados); dónde acaban sale del
// sangrado, como al plegar. Va encima del código, sin moverlo. shell.js lo descarga donde hay símbolos; al cargarlo en node no toca el documento.
import { tx } from './idioma.js'
import { sangrias, SIGUE, lineasDe } from './plegado.js'

const CAJA = '.codigo[data-ambitos]'
const ALTO = 24

// finDe es el índice de la última línea de lo que abre la línea i; niveles es el sangrado de cada una (sangrias) y textos, su
// contenido.
export const finDe = (niveles, textos, i) => {
  const base = niveles[i]
  let ultima = i
  for (let j = i + 1; j < niveles.length; j++) {
    const s = niveles[j]
    if (s === -1) continue
    if (s === SIGUE || s > base) {
      ultima = j
      continue
    }
    if (s === base) {
      const t = textos[j].trim()
      // Firma partida, llave en su línea, etiqueta o rescate: sigue dentro.
      if (/^([)\]{]|(rescue|ensure)\b|\w+:$)/.test(t)) {
        ultima = j
        continue
      }
      if (/^(\}|end\b)/.test(t)) return j
    }
    return ultima
  }
  return ultima
}

// ambitoDe es el comienzo más interior que queda por encima de la línea n y la contiene; -1 si ninguno. inicios va en orden.
export const ambitoDe = (inicios, fin, n) => {
  let out = -1
  for (const i of inicios) {
    if (i >= n) break
    if (fin(i) >= n) out = i
  }
  return out
}

const hechas = new WeakMap()
const datos = (caja) => {
  let d = hechas.get(caja)
  if (d) return d
  const lineas = lineasDe(caja)
  const niveles = sangrias(lineas.map((x) => x.l))
  const textos = lineas.map((x) => x.l.texto)
  const primera = lineas[0]?.n
  const inicios = caja.dataset.ambitos.split(' ').map((n) => +n - primera).filter((i) => i >= 0 && i < lineas.length)
  const fines = new Map()
  const fin = (i) => {
    if (!fines.has(i)) fines.set(i, finDe(niveles, textos, i))
    return fines.get(i)
  }
  d = { primera, inicios, fin }
  hechas.set(caja, d)
  return d
}

// La primera fila que asoma por debajo de limite, sin recorrer los trozos que quedan arriba.
const primeraVisible = (caja, limite) => {
  for (const t of caja.querySelectorAll('.trozo')) {
    if (t.getBoundingClientRect().bottom <= limite) continue
    if (t.matches('.llano')) window.jighub.abre(t)
    for (const f of t.children) if (f.getBoundingClientRect().bottom > limite) return f
  }
  return null
}

const crea = (caja) => {
  const cab = document.createElement('div')
  cab.className = 'cab-fija'
  const b = document.createElement('button')
  b.type = 'button'
  b.title = tx('Go to the start', 'Ir al inicio')
  b.append(document.createElement('b'), document.createElement('span'))
  cab.append(b)
  caja.prepend(cab)
  return cab
}

const pinta = (caja) => {
  let cab = caja.querySelector(':scope>.cab-fija')
  // Arriba del todo no hay nada que enseñar: ni se miden ni se leen las filas, que en un archivo largo son miles.
  // En un archivo largo hace falta tramos.js, que lee y abre sus bloques.
  const borde = caja.scrollTop > 0 && (window.jighub.lineas || !caja.querySelector('.llano')) ? caja.getBoundingClientRect() : null
  const vista = borde && primeraVisible(caja, borde.top + ALTO + 1)
  const d = vista && datos(caja)
  const i = d ? ambitoDe(d.inicios, d.fin, +vista.id.slice(1) - d.primera) : -1
  if (i < 0) {
    if (cab) cab.hidden = true
    return
  }
  cab ||= crea(caja)
  cab.hidden = false
  const n0 = d.primera + i
  const fila = window.jighub.filaDe?.(n0) || document.getElementById('L' + n0) // un tramo recién pintado trae filas nuevas
  const l = fila.querySelector(':scope>.l') || fila
  const [boton] = cab.children
  const [numero, texto] = boton.children
  const n = fila.id.slice(1)
  if (cab.dataset.linea !== n) {
    cab.dataset.linea = n
    numero.textContent = n
    texto.replaceChildren(...[...l.childNodes].map((x) => x.cloneNode(true)))
    // Dentro de un botón no puede haber enlaces.
    for (const a of texto.querySelectorAll('a')) {
      const s = document.createElement('span')
      s.className = a.className
      s.append(...a.childNodes)
      a.replaceWith(s)
    }
    const dentro = l.textContent.trim()
    boton.setAttribute('aria-label', tx(`Inside ${dentro}, line ${n}. Go to its start`, `Dentro de ${dentro}, línea ${n}. Ir a su inicio`))
  }
  // El número y el texto, en las mismas columnas que las filas (con o sin autoría).
  numero.style.width = `${caja.querySelector('.f>.n').getBoundingClientRect().right - borde.left}px`
  texto.style.padding = `0 16px 0 ${getComputedStyle(l).paddingLeft}`
  texto.scrollLeft = caja.scrollLeft
}

if (typeof document !== 'undefined') {
  let pendiente = false
  // «scroll» no burbujea: se oye al capturar.
  document.addEventListener(
    'scroll',
    (e) => {
      const caja = e.target
      if (pendiente || !caja.matches?.(CAJA)) return
      pendiente = true
      requestAnimationFrame(() => {
        pendiente = false
        pinta(caja)
      })
    },
    { capture: true, passive: true },
  )
  // Llega después de la página: quien abrió con #L ya está desplazado. Se mira tras pintar, sin forzar antes la maqueta.
  const ya = document.querySelector(CAJA)
  if (ya) requestAnimationFrame(() => setTimeout(() => pinta(ya)))
  document.addEventListener('click', (e) => {
    const cab = e.target.closest?.('.cab-fija')
    if (!cab) return
    const caja = cab.parentElement
    const fila = window.jighub.filaDe?.(+cab.dataset.linea) || document.getElementById('L' + cab.dataset.linea)
    if (!fila) return
    caja.scrollTop += fila.getBoundingClientRect().top - caja.getBoundingClientRect().top - ALTO
    fila.querySelector(':scope>.n')?.focus({ preventScroll: true })
  })
}
