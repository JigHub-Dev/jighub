// Qué palabras cambiaron dentro de una línea: cada quitada se compara con la añadida que le toca en su bloque. Sin DOM.
import { K } from './dos-columnas.js'

// Más largas, o con más piezas distintas que comparar, se quedan sin marcas: la línea entera ya va en color.
export const LARGO = 600
const TOPE = 4e4
// Con menos de esta parte en común son dos líneas distintas, y marcar casi todo solo estorba.
const PARECIDO = 0.3

const PIEZAS = /[\p{L}\p{N}_]+|\s+|[^\p{L}\p{N}_\s]/gu

const letras = (s) => s.replace(/\s+/g, '').length

// cambios(a, b): [tramos de a, tramos de b], cada tramo [desde, hasta) en caracteres; null si no vale la pena marcar.
export function cambios(a, b) {
  if (a === b || a.length > LARGO || b.length > LARGO) return null
  const x = a.match(PIEZAS) || [], y = b.match(PIEZAS) || []
  let ini = 0
  while (ini < x.length && ini < y.length && x[ini] === y[ini]) ini++
  let fin = 0
  while (fin < x.length - ini && fin < y.length - ini && x[x.length - 1 - fin] === y[y.length - 1 - fin]) fin++
  const n = x.length - ini - fin, m = y.length - ini - fin
  if (n * m > TOPE) return null
  const t = new Int32Array((n + 1) * (m + 1))
  const en = (i, j) => i * (m + 1) + j
  for (let i = n - 1; i >= 0; i--)
    for (let j = m - 1; j >= 0; j--) t[en(i, j)] = x[ini + i] === y[ini + j] ? t[en(i + 1, j + 1)] + 1 : Math.max(t[en(i + 1, j)], t[en(i, j + 1)])
  const igualX = new Array(x.length).fill(false), igualY = new Array(y.length).fill(false)
  for (let i = 0; i < ini; i++) igualX[i] = igualY[i] = true
  for (let i = 0; i < fin; i++) igualX[x.length - 1 - i] = igualY[y.length - 1 - i] = true
  for (let i = 0, j = 0; i < n && j < m; ) {
    if (x[ini + i] === y[ini + j]) {
      igualX[ini + i++] = true
      igualY[ini + j++] = true
    } else if (t[en(i + 1, j)] >= t[en(i, j + 1)]) i++
    else j++
  }
  const comun = x.reduce((s, p, i) => (igualX[i] ? s + letras(p) : s), 0)
  if (comun < PARECIDO * Math.max(letras(a), letras(b))) return null
  return [tramos(x, igualX), tramos(y, igualY)]
}

// Las piezas que no son iguales, juntando las que solo separa un espacio: dos palabras seguidas se ven como un tramo.
function tramos(piezas, igual) {
  const out = []
  let desde = 0, puente = true
  piezas.forEach((p, i) => {
    const hasta = desde + p.length
    if (!igual[i]) {
      if (out.length && puente) out[out.length - 1][1] = hasta
      else out.push([desde, hasta])
      puente = true
    } else if (p.trim()) puente = false
    desde = hasta
  })
  return out
}

// porFila(raw): la función que da los tramos cambiados de una fila, o null. El emparejado (la primera quitada de un bloque con
// la primera añadida, y así) se hace de una vez; las palabras, solo de las filas que se llegan a pintar.
export function porFila(raw) {
  const pareja = new Map()
  let quitadas = [], anadidas = []
  const cierra = () => {
    for (let j = 0; j < Math.min(quitadas.length, anadidas.length); j++) {
      const p = [quitadas[j], anadidas[j], undefined]
      pareja.set(quitadas[j], p)
      pareja.set(anadidas[j], p)
    }
    quitadas = []
    anadidas = []
  }
  for (const r of raw) {
    if (r[0] === K.del) {
      if (anadidas.length) cierra()
      quitadas.push(r)
    } else if (r[0] === K.add) anadidas.push(r)
    else if (r[0] !== K.meta) cierra()
  }
  cierra()
  return (r) => {
    const p = pareja.get(r)
    if (!p) return null
    if (p[2] === undefined) p[2] = cambios(p[0][3], p[1][3])
    return p[2] && p[2][r === p[0] ? 0 : 1]
  }
}

// parte: los trozos de color partidos por los tramos; lo que cae dentro lleva «+» detrás de su clase.
export function parte(partes, rangos) {
  const out = []
  let desde = 0, k = 0
  for (const [texto, clase] of partes) {
    const hasta = desde + texto.length
    let a = desde
    while (k < rangos.length && rangos[k][0] < hasta) {
      const [x, y] = rangos[k]
      const ix = Math.max(x, a), fx = Math.min(y, hasta)
      if (ix > a) out.push([texto.slice(a - desde, ix - desde), clase])
      if (fx > ix) out.push([texto.slice(ix - desde, fx - desde), clase + '+'])
      a = Math.max(a, fx)
      if (y > hasta) break // sigue en el trozo siguiente
      k++
    }
    if (a < hasta) out.push([texto.slice(a - desde), clase])
    desde = hasta
  }
  return out
}
