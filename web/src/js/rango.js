// Comentar un rango de líneas del diff: qué líneas entran entre dos filas. Sin DOM, para poder probarlo.
// Un rango es de un solo lado («o» antes, «n» después), de números seguidos y sin salir de su bloque.
import { K } from './dos-columnas.js'

// El mismo tope que comprueba el servidor (conv.MaxRangeLines).
export const MAX_RANGO = 200

const esLinea = (r) => r[0] === K.ctx || r[0] === K.add || r[0] === K.del

// El número de la fila en ese lado, o 0 si no está en él. Una fila es [tipo, númeroViejo, númeroNuevo, texto, ...].
export const numeroLado = (r, lado) => {
  if (!r || !esLinea(r)) return 0
  if (lado === 'o') return r[0] === K.add ? 0 : r[1]
  return r[0] === K.del ? 0 : r[2]
}

// Las claves de una fila para colgar y marcar («o7», «n12»). Una línea sin cambios está en los dos lados.
export const clavesDe = (r) => ['o', 'n'].flatMap((lado) => (numeroLado(r, lado) ? [lado + numeroLado(r, lado)] : []))

// Las claves de todas las líneas de un rango {lado, desde, hasta}.
export function clavesDeRango(rg) {
  const out = []
  if (rg) for (let n = rg.desde; n <= rg.hasta && out.length < MAX_RANGO; n++) out.push(rg.lado + n)
  return out
}

export const dentro = (rg, r) => {
  const n = rg ? numeroLado(r, rg.lado) : 0
  return n > 0 && n >= rg.desde && n <= rg.hasta
}

// El lado de un rango que va de la fila a a la b. En dos columnas manda la columna. En unificado, lo quitado es «o» y lo
// añadido «n»; desde una línea sin cambios decide el otro extremo (y, si tampoco cambió, lo que haya en medio).
function ladoDe(raw, ia, ib, columna) {
  if (columna) return columna
  const a = raw[ia][0], b = raw[ib][0]
  if (a === K.del) return 'o'
  if (a === K.add || b === K.add) return 'n'
  if (b === K.del) return 'o'
  let quita = false
  for (let i = Math.min(ia, ib); i <= Math.max(ia, ib); i++) {
    if (raw[i][0] === K.add) return 'n'
    if (raw[i][0] === K.del) quita = true
  }
  return quita ? 'o' : 'n'
}

// El rango de la fila a hasta la b (filas de `raw`, sin plegar): {lado, desde, hasta, ultima}, o null si a no está en el lado.
// Se corta antes de otro bloque y a las MAX_RANGO líneas; `ultima` es la fila más lejana a la que se llegó desde a.
export function rango(raw, a, b, columna) {
  const ia = raw.indexOf(a), ib = raw.indexOf(b)
  if (ia < 0 || ib < 0 || a[5]) return null // a[5]: fuera del diff (entero.js)
  const lado = ladoDe(raw, ia, ib, columna)
  const x = numeroLado(a, lado)
  if (!x) return null
  const paso = ib < ia ? -1 : 1
  let ultima = a, cuantas = 0
  for (let i = ia; raw[i] && raw[i][0] !== K.hunk && !raw[i][5]; i += paso) {
    if (numeroLado(raw[i], lado)) {
      if (cuantas === MAX_RANGO) break
      ultima = raw[i]
      cuantas++
    }
    if (i === ib) break
  }
  const y = numeroLado(ultima, lado)
  return { lado, desde: Math.min(x, y), hasta: Math.max(x, y), ultima }
}

// La fila de línea que sigue a r hacia abajo (paso 1) o hacia arriba (-1) dentro de su bloque; con columna, solo las de ese
// lado. null si el bloque se acaba.
export function siguiente(raw, r, paso, columna) {
  const desde = raw.indexOf(r)
  if (desde < 0) return null
  for (let i = desde + paso; raw[i] && raw[i][0] !== K.hunk && !raw[i][5]; i += paso) {
    if (esLinea(raw[i]) && (!columna || numeroLado(raw[i], columna))) return raw[i]
  }
  return null
}

// Desde qué línea puede empezar como muy pronto el rango que acaba en la fila r.
export function primeraPosible(raw, r, lado) {
  const rg = rango(raw, r, raw[0], lado) // hacia arriba, hasta la cabecera de su bloque o el tope
  return rg ? rg.desde : numeroLado(r, lado)
}

// El bloque ```suggestion con el texto de las líneas; la valla se alarga si el texto trae la suya.
export function bloqueSugerencia(texto) {
  const vallas = texto.match(/^\s*`{3,}/gm) || []
  const valla = '`'.repeat(Math.max(3, ...vallas.map((v) => v.trim().length + 1)))
  return `${valla}suggestion\n${texto}\n${valla}`
}
