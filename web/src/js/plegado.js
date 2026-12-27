// Plegar bloques en la vista de archivo (docs/diseno/PLEGAR-BLOQUES.md). Un bloque es una línea y las que la siguen con más
// sangrado; lo que sigue dentro de un comentario o de una cadena abiertos antes no cuenta como sangrado. El estado vive en las filas: data-fin (última línea del bloque) en la que lo abre y .f-plegada si está cerrado.
// codigo.js lo conecta a los eventos; al importarlo no toca el documento (las pruebas lo cargan en node).

import { tx, txn } from './idioma.js'

// sangria son las columnas de sangrado de una línea, o -1 si está en blanco.
export const sangria = (texto, tab = 4) => {
  let n = 0
  for (const c of texto) {
    if (c === ' ') n++
    else if (c === '\t') n += tab - (n % tab)
    else if (c === '\n' || c === '\r') break
    else return n
  }
  return -1
}

// Sigue dentro de lo de antes (cadena, comentario o racha de comentarios): no abre ni cierra bloques.
export const SIGUE = -2

const APERTURAS = ['"""', "'''", '<!--', '/*', '"', "'", '`']
const CIERRES = { '<!--': '-->', '/*': '*/' }

// queda recorre lo que una línea tiene coloreado como cadena o comentario, partiendo del cierre que se esperaba, y devuelve el
// que sigue faltando ('' si nada quedó abierto). Un comentario de línea no abre nada con lo que lleve detrás.
export const queda = (texto, cierre = '') => {
  for (let i = 0; i < texto.length; ) {
    if (cierre) {
      if (texto.startsWith(cierre, i)) {
        i += cierre.length
        cierre = ''
      } else i += texto[i] === '\\' && cierre.length === 1 && cierre !== '`' ? 2 : 1
      continue
    }
    const abre = APERTURAS.find((a) => texto.startsWith(a, i))
    if (abre) {
      cierre = CIERRES[abre] || abre
      i += abre.length
    } else if (texto[i] === '#' || texto.startsWith('//', i) || texto.startsWith('--', i)) break
    else i++
  }
  return cierre
}

// sangrias da el sangrado de cada línea mirando la sintaxis. Cada línea es { texto, pintado, arranca, comentario }: pintado es
// lo coloreado como cadena o comentario, arranca dice que la línea empieza así desde la primera columna y comentario, que no
// tiene otra cosa.
export const sangrias = (lineas) => {
  let cierre = ''
  return lineas.map((l, i) => {
    const s = sangria(l.texto)
    if (s < 0) return s
    const dentro = !!cierre && l.arranca
    cierre = queda(l.pintado, dentro ? cierre : '')
    return dentro || (l.comentario && lineas[i - 1]?.comentario) ? SIGUE : s
  })
}

// bloques recibe el sangrado de cada línea y devuelve índice que abre → índice donde acaba. Las líneas en blanco del final no
// entran en el bloque, ni la llave que lo cierra (tiene el sangrado de la que abre).
export const bloques = (niveles) => {
  const fin = new Map()
  const abiertos = []
  let ultima = -1 // última línea con algo escrito
  const cierra = (hasta) => {
    while (abiertos.length && niveles[abiertos.at(-1)] >= hasta) {
      const i = abiertos.pop()
      if (ultima > i) fin.set(i, ultima)
    }
  }
  niveles.forEach((s, i) => {
    if (s === SIGUE && abiertos.length) ultima = i
    if (s < 0) return
    cierra(s)
    abiertos.push(i)
    ultima = i
  })
  cierra(0)
  return fin
}

const CAJA = '#vista-codigo[data-perma] .codigo, #vista-codigo.vista-json .codigo' // las citas no se pliegan
const caja = () => document.querySelector(CAJA)
const filas = (c) => [...c.querySelectorAll('.f')]
// En el JSON formateado las filas no llevan id: el número está en su margen.
const linea = (f) => (f.id ? +f.id.slice(1) : +f.querySelector(':scope>.n').dataset.n)
// Donde el navegador sabe buscar dentro de lo escondido (hidden="until-found"), «Buscar en la página» abre el bloque.
const BUSCABLE = typeof document !== 'undefined' && 'onbeforematch' in document.documentElement

const tipo = (clase) => (/^hl-(c|c1|cm|cs|ch)$/.test(clase) ? 'c' : /^hl-(s[a-z0-9]?|dl)$/.test(clase) ? 's' : '')
const lee = (l) => {
  const texto = l.textContent
  let pintado = ''
  let notas = ''
  for (const e of l.children) {
    const t = tipo(e.className)
    if (t) pintado += e.textContent
    if (t === 'c') notas += e.textContent
  }
  const primero = l.firstChild
  const sin = (x) => x.replace(/\s/g, '')
  return { texto, pintado, arranca: !!primero && primero === l.firstElementChild && tipo(primero.className) !== '', comentario: notas !== '' && sin(notas) === sin(texto) }
}

// autoriaALaVista repite quién escribió un tramo en su primera línea visible cuando la que lo decía quedó plegada.
const autoriaALaVista = (c) => {
  for (const b of c.querySelectorAll('.bl-copia')) {
    b.replaceChildren()
    b.classList.remove('bl-copia')
  }
  let tx
  let fuente = null
  let dicho = false
  for (const f of filas(c)) {
    if (f.dataset.tx !== tx) {
      tx = f.dataset.tx
      fuente = null
      dicho = false
    }
    const bl = f.querySelector(':scope>.bl')
    if (!bl) continue
    const tiene = !!bl.querySelector('.bl-n')
    if (tiene) fuente ||= bl
    if (f.classList.contains('f-oculta')) continue
    if (tiene) dicho = true
    else if (!dicho && fuente) {
      bl.append(...[...fuente.childNodes].map((n) => n.cloneNode(true)))
      bl.classList.add('bl-copia')
      dicho = true
    }
  }
}
const botonTodo = () => document.querySelector('[data-plegar-todo]')

const pintaTodo = (c) => {
  const b = botonTodo()
  if (!b) return
  b.hidden = !(c?.dataset.plegable > 0)
  const texto = b.querySelector('span')
  if (texto && !b.hidden) texto.textContent = c.querySelector('.f-plegada') ? tx('Expand all', 'Desplegar todo') : tx('Collapse all', 'Plegar todo')
}

// aplica esconde lo que cae dentro de un bloque cerrado. Un trozo con líneas escondidas deja de omitirse fuera de la vista: su
// altura ya no es la que el CSS supone.
const aplica = (c) => {
  // Lo cerrado puede alcanzar filas que aún van en bloque.
  if (c.querySelector('.f-plegada')) window.jighub.abreTodo?.()
  let hasta = 0
  for (const f of filas(c)) {
    const oculta = linea(f) <= hasta
    f.classList.toggle('f-oculta', oculta)
    if (BUSCABLE) {
      if (oculta) f.setAttribute('hidden', 'until-found')
      else f.removeAttribute('hidden')
    }
    if (!f.dataset.fin) continue
    const cerrado = f.classList.contains('f-plegada')
    f.querySelector(':scope>.pliegue')?.setAttribute('aria-expanded', String(!cerrado))
    if (cerrado) hasta = Math.max(hasta, +f.dataset.fin)
  }
  for (const t of c.querySelectorAll('.trozo')) {
    const n = t.querySelectorAll(':scope>.f-oculta').length
    t.classList.toggle('trozo-plegado', n > 0)
    // Con el trozo entero escondido del todo, el navegador no podría encontrar lo de dentro.
    t.hidden = !BUSCABLE && n > 0 && n === t.children.length
  }
  autoriaALaVista(c)
  pintaTodo(c)
}

// Lo que estaba cerrado se guarda antes de que htmx cambie la vista (la autoría llega después que el código).
let guardado = { perma: '', lineas: [] }
export const recuerda = () => {
  const c = caja()
  if (!c || c.dataset.plegable === undefined) return
  guardado = { perma: c.closest('#vista-codigo').dataset.perma, lineas: [...c.querySelectorAll('.f-plegada')].map(linea) }
}

// El texto de una fila: su .l o, si va en texto plano, ella misma.
const cuerpoDe = (f) => f.querySelector(':scope>.l') || f

// lineasDe son las líneas de la caja en orden, cada una con su número y lo que lee de ella: de su fila, o de su bloque (llanas.js).
export const lineasDe = (c) =>
  [...c.querySelectorAll('.f, .llano')].flatMap((e) => (e.matches('.llano') ? window.jighub.lineas(e) : { fila: e, n: linea(e), l: lee(cuerpoDe(e)) }))

// Las filas en texto plano no llevan botón (no se vería y en un archivo largo son miles): se pone al pintarlas.
const botones = (c) => {
  for (const fila of c.querySelectorAll('.f[data-fin]:not(.llana)')) {
    if (fila.querySelector(':scope>.pliegue')) continue
    const n = linea(fila)
    const dentro = +fila.dataset.fin - n
    const b = document.createElement('button')
    b.type = 'button'
    b.className = 'pliegue'
    b.title = tx('Collapse or expand the block', 'Plegar o desplegar el bloque')
    // El nombre no cambia: el estado lo dice aria-expanded.
    const nombre = txn(dentro, [`Block at line ${n}, %s line`, `Block at line ${n}, %s lines`], [`Bloque de la línea ${n}, %s línea`, `Bloque de la línea ${n}, %s líneas`])
    b.setAttribute('aria-label', nombre)
    b.setAttribute('aria-expanded', String(!fila.classList.contains('f-plegada')))
    fila.insertBefore(b, fila.querySelector(':scope>.l'))
  }
}

const monta = (c) => {
  for (const b of c.querySelectorAll('.pliegue')) b.remove()
  const cerradas = guardado.perma === c.closest('#vista-codigo').dataset.perma ? new Set(guardado.lineas) : new Set()
  if (cerradas.size) window.jighub.abreTodo?.()
  const todas = lineasDe(c)
  const fin = bloques(sangrias(todas.map((x) => x.l)))
  c.dataset.plegable = String(fin.size)
  for (const [i, j] of fin) {
    const { fila, pon, n } = todas[i]
    const hasta = todas[j].n
    // Lo de un bloque se apunta en él y pasa a sus filas cuando se arman o se pintan.
    if (pon) pon(hasta)
    else {
      fila.dataset.fin = hasta
      fila.classList.toggle('f-plegada', cerradas.has(n))
    }
  }
  botones(c)
  // Sin nada cerrado ni escondido no hay por qué recorrer todas las filas.
  if (cerradas.size || c.querySelector('.f-plegada, .f-oculta, .bl-copia')) aplica(c)
  else pintaTodo(c)
}

// prepara pone los botones si la vista aún no los tiene; se puede llamar tras cada cambio de la página.
export const prepara = () => {
  const c = caja()
  if (c && (c.dataset.plegable === undefined || (c.dataset.plegable !== '0' && !c.querySelector('.f[data-fin], .llano')))) {
    // En un archivo largo (filas en texto plano) calcular los bloques espera a que la página esté pintada.
    if (!c.querySelector('.llana, .llano')) return monta(c)
    c.dataset.plegable = '0'
    // Los bloques los lee tramos.js: si aún no llegó, se le espera.
    const ya = () => c.isConnected && (window.jighub.lineas ? monta(c) : setTimeout(ya, 99))
    requestAnimationFrame(() => setTimeout(ya))
  } else pintaTodo(c)
}

// revela abre los bloques que esconden alguna línea entre a y b.
export const revela = (a, b = a) => {
  const c = caja()
  if (!c) return
  let cambio = false
  for (const f of c.querySelectorAll('.f-plegada')) {
    if (a <= +f.dataset.fin && b > linea(f)) {
      f.classList.remove('f-plegada')
      cambio = true
    }
  }
  if (cambio) aplica(c)
}

export const alterna = (boton) => {
  const f = boton.closest('.f')
  f.classList.toggle('f-plegada')
  aplica(f.closest('.codigo'))
}

// pliegaTodo cierra todos los bloques, o los abre si ya hay alguno cerrado. Devuelve si quedaron cerrados.
export const pliegaTodo = () => {
  const c = caja()
  if (!c) return false
  window.jighub.abreTodo?.()
  const cerrar = !c.querySelector('.f-plegada')
  for (const f of c.querySelectorAll('.f[data-fin]')) f.classList.toggle('f-plegada', cerrar)
  aplica(c)
  return cerrar
}

// Lo encontrado con «Buscar en la página» dentro de un bloque cerrado lo abre.
if (typeof document !== 'undefined') {
  // Un tramo recién pintado (tramos.js): sus botones y, si tenía bloques cerrados, esconderlos.
  document.addEventListener('jh:tramo', (e) => {
    const c = caja()
    if (!c) return
    botones(c)
    if (e.detail) aplica(c)
  })
  document.addEventListener('beforematch', (e) => {
    const f = e.target.closest?.('.f')
    if (f) revela(linea(f))
  })
}
