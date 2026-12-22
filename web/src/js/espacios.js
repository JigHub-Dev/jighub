// Ocultar lo que solo cambió en espacios, como `git diff -w` pero sobre las filas del diff ya calculado. Sin DOM.
import { K } from './dos-columnas.js'

// Con más quitadas × añadidas que esto un bloque se deja como está: compararlas todas con todas congelaría la página.
export const TOPE = 1e6

// Las filas de un bloque emparejadas por la subsecuencia común más larga de su texto sin espacios: [[quitada, añadida], …].
function parejas(quitadas, anadidas, largo) {
  const n = quitadas.length, m = anadidas.length
  if (!n || !m || n * m > TOPE) return []
  // Una línea cortada para pintarla no se compara: lo que la distingue puede estar en lo que no llegó.
  const clave = ({ r }) => (r[3].length > largo ? null : r[3].replace(/\s+/g, ''))
  const a = quitadas.map(clave), b = anadidas.map(clave)
  const igual = (i, j) => a[i] !== null && a[i] === b[j]
  const t = new Int32Array((n + 1) * (m + 1))
  const en = (i, j) => i * (m + 1) + j
  for (let i = n - 1; i >= 0; i--)
    for (let j = m - 1; j >= 0; j--) t[en(i, j)] = igual(i, j) ? t[en(i + 1, j + 1)] + 1 : Math.max(t[en(i + 1, j)], t[en(i, j + 1)])
  const out = []
  for (let i = 0, j = 0; i < n && j < m; ) {
    if (igual(i, j)) out.push([i++, j++])
    else if (t[en(i + 1, j)] >= t[en(i, j + 1)]) i++
    else j++
  }
  return out
}

// {raw, ocultas}: las filas con cada pareja que solo difiere en espacios convertida en una línea sin cambios (número viejo de la
// quitada; número nuevo, texto y color de la añadida), y cuántas fueron. Una fila es [tipo, númeroViejo, númeroNuevo, texto, ...].
export function sinEspacios(raw, largo = Infinity) {
  const out = []
  let ocultas = 0
  for (let i = 0; i < raw.length; ) {
    if (raw[i][0] !== K.del && raw[i][0] !== K.add) {
      out.push(raw[i++])
      continue
    }
    // Un bloque: quitadas y luego añadidas, cada una con su aviso de «sin salto de línea» si lo trae.
    const quitadas = [], anadidas = []
    let ultima = null
    for (; i < raw.length; i++) {
      const t = raw[i][0]
      if (t === K.del && !anadidas.length) quitadas.push((ultima = { r: raw[i], tras: [] }))
      else if (t === K.add) anadidas.push((ultima = { r: raw[i], tras: [] }))
      else if (t === K.meta && ultima) ultima.tras.push(raw[i])
      else break
    }
    let q = 0, a = 0
    const hasta = (finQ, finA) => {
      for (; q < finQ; q++) out.push(quitadas[q].r, ...quitadas[q].tras)
      for (; a < finA; a++) out.push(anadidas[a].r, ...anadidas[a].tras)
    }
    for (const [x, y] of parejas(quitadas, anadidas, largo)) {
      hasta(x, y)
      const nueva = anadidas[y].r
      out.push([K.ctx, quitadas[x].r[1], nueva[2], nueva[3], nueva[4]])
      ocultas++
      q++
      a++
    }
    hasta(quitadas.length, anadidas.length)
  }
  return { raw: out, ocultas }
}

const CLAVE = 'jighub_diff_espacios'

// Si la persona eligió ocultarlos. Sin almacén (bloqueado o lleno) se ven.
export function leeOcultar(almacen = () => localStorage) {
  try {
    return almacen().getItem(CLAVE) === 'ocultos'
  } catch {
    return false
  }
}

export function guardaOcultar(ocultar, almacen = () => localStorage) {
  try {
    almacen().setItem(CLAVE, ocultar ? 'ocultos' : 'todos')
  } catch {
    // no se recuerda, pero la elección vale mientras la página siga abierta
  }
}
