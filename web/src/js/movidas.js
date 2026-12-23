// Código que solo cambió de sitio dentro del archivo: un tramo quitado que reaparece añadido en otro bloque (como
// `git diff --color-moved`, sin contar la sangría). Sin DOM.
import { K } from './dos-columnas.js'

const MINIMO = 3 // líneas seguidas
const LETRAS = 40 // y con algo dentro: tres llaves de cierre no son código movido
const CANDIDATAS = 50 // sitios que se prueban para una línea que se repite mucho
const TOPE = 20000 // filas; con más, no se busca

// movidas(raw): el conjunto de filas, quitadas y añadidas, que son de un tramo movido.
export function movidas(raw) {
  const out = new Set()
  if (raw.length > TOPE) return out
  const texto = raw.map((r) => (r[0] === K.add || r[0] === K.del ? r[3].trim() : null))
  const bloque = new Int32Array(raw.length)
  const anadidas = new Map()
  for (let i = 0, b = 0; i < raw.length; i++) {
    const t = raw[i][0]
    if (t !== K.add && t !== K.del && t !== K.meta) b++
    bloque[i] = b
    if (t !== K.add || !texto[i]) continue
    if (!anadidas.has(texto[i])) anadidas.set(texto[i], [])
    anadidas.get(texto[i]).push(i)
  }
  for (let i = 0; i < raw.length; i++) {
    if (raw[i][0] !== K.del || !texto[i]) continue
    let mejor = 0, donde = -1
    for (const j of (anadidas.get(texto[i]) || []).slice(0, CANDIDATAS)) {
      // En el mismo bloque es una línea reescrita (o resangrada) en su sitio, no un traslado.
      if (bloque[j] === bloque[i] || out.has(raw[j])) continue
      let n = 0
      while (raw[i + n]?.[0] === K.del && raw[j + n]?.[0] === K.add && texto[i + n] === texto[j + n] && !out.has(raw[j + n])) n++
      if (n > mejor) (mejor = n), (donde = j)
    }
    if (mejor < MINIMO) continue
    let letras = 0
    for (let k = 0; k < mejor; k++) letras += texto[i + k].replace(/\s+/g, '').length
    if (letras < LETRAS) continue
    for (let k = 0; k < mejor; k++) out.add(raw[i + k]).add(raw[donde + k])
    i += mejor - 1
  }
  return out
}
