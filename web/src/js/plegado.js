// Plegar bloques en la vista de archivo (docs/diseno/PLEGAR-BLOQUES.md). Un bloque es una línea y las que la siguen con más
// sangrado. El estado vive en las filas: data-fin (última línea del bloque) en la que lo abre y .f-plegada si está cerrado.
// codigo.js lo conecta a los eventos; al importarlo no toca el documento (las pruebas lo cargan en node).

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

// bloques recibe el sangrado de cada línea y devuelve índice que abre → índice donde acaba. Las líneas en blanco del final no
// entran en el bloque, ni la llave que lo cierra (tiene el sangrado de la que abre).
export const bloques = (sangrias) => {
  const fin = new Map()
  const abiertos = []
  let ultima = -1 // última línea con algo escrito
  const cierra = (hasta) => {
    while (abiertos.length && sangrias[abiertos.at(-1)] >= hasta) {
      const i = abiertos.pop()
      if (ultima > i) fin.set(i, ultima)
    }
  }
  sangrias.forEach((s, i) => {
    if (s < 0) return
    cierra(s)
    abiertos.push(i)
    ultima = i
  })
  cierra(0)
  return fin
}

const CAJA = '#vista-codigo[data-perma] .codigo' // el JSON formateado y las citas no llevan data-perma
const caja = () => document.querySelector(CAJA)
const filas = (c) => [...c.querySelectorAll('.f[id]')]
const linea = (f) => +f.id.slice(1)
const botonTodo = () => document.querySelector('[data-plegar-todo]')

const pintaTodo = (c) => {
  const b = botonTodo()
  if (!b) return
  b.hidden = !c || !c.querySelector('.pliegue')
  const texto = b.querySelector('span')
  if (texto && !b.hidden) texto.textContent = c.querySelector('.f-plegada') ? 'Desplegar todo' : 'Plegar todo'
}

// aplica esconde lo que cae dentro de un bloque cerrado. Un trozo con líneas escondidas deja de omitirse fuera de la vista: su
// altura ya no es la que el CSS supone.
const aplica = (c) => {
  let hasta = 0
  for (const f of filas(c)) {
    f.classList.toggle('f-oculta', linea(f) <= hasta)
    if (!f.dataset.fin) continue
    const cerrado = f.classList.contains('f-plegada')
    f.querySelector(':scope > .pliegue')?.setAttribute('aria-expanded', String(!cerrado))
    if (cerrado) hasta = Math.max(hasta, +f.dataset.fin)
  }
  for (const t of c.querySelectorAll('.trozo')) {
    const n = t.querySelectorAll(':scope > .f-oculta').length
    t.classList.toggle('trozo-plegado', n > 0)
    t.hidden = n > 0 && n === t.children.length
  }
  pintaTodo(c)
}

// Lo que estaba cerrado se guarda antes de que htmx cambie la vista (la autoría llega después que el código).
let guardado = { perma: '', lineas: [] }
export const recuerda = () => {
  const c = caja()
  if (!c || c.dataset.plegable === undefined) return
  guardado = { perma: c.closest('#vista-codigo').dataset.perma, lineas: [...c.querySelectorAll('.f-plegada')].map(linea) }
}

const monta = (c) => {
  for (const b of c.querySelectorAll('.pliegue')) b.remove()
  const f = filas(c)
  const fin = bloques(f.map((x) => sangria(x.querySelector(':scope > .l')?.textContent ?? '')))
  c.dataset.plegable = String(fin.size)
  const cerradas = guardado.perma === c.closest('#vista-codigo').dataset.perma ? new Set(guardado.lineas) : new Set()
  for (const [i, j] of fin) {
    const fila = f[i]
    const n = linea(fila)
    const dentro = linea(f[j]) - n
    fila.dataset.fin = String(linea(f[j]))
    fila.classList.toggle('f-plegada', cerradas.has(n))
    const b = document.createElement('button')
    b.type = 'button'
    b.className = 'pliegue'
    b.title = 'Plegar o desplegar el bloque'
    // El nombre no cambia: el estado lo dice aria-expanded.
    b.setAttribute('aria-label', `Bloque de la línea ${n}, ${dentro === 1 ? '1 línea' : dentro + ' líneas'}`)
    b.setAttribute('aria-expanded', 'true')
    fila.querySelector(':scope > .l').before(b)
  }
  aplica(c)
}

// prepara pone los botones si la vista aún no los tiene; se puede llamar tras cada cambio de la página.
export const prepara = () => {
  const c = caja()
  if (c && (c.dataset.plegable === undefined || (c.dataset.plegable !== '0' && !c.querySelector('.pliegue')))) monta(c)
  else pintaTodo(c)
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
  const cerrar = !c.querySelector('.f-plegada')
  for (const f of c.querySelectorAll('.f[data-fin]')) f.classList.toggle('f-plegada', cerrar)
  aplica(c)
  return cerrar
}
