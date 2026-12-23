// Saltar entre cambios con el teclado (n y p). Un cambio es una tanda de líneas quitadas o añadidas seguidas. Sin DOM.
import { K } from './dos-columnas.js'

// inicios: las posiciones de `rows` donde empieza cada tanda. El aviso de «sin salto de línea» no la parte.
export function inicios(rows) {
  const out = []
  let dentro = false
  for (let i = 0; i < rows.length; i++) {
    const t = rows[i][0]
    if (t === K.meta) continue
    const cambio = t === K.add || t === K.del
    if (cambio && !dentro) out.push(i)
    dentro = cambio
  }
  return out
}

// salto: la tanda que sigue (d > 0) o precede (d < 0) a la fila `desde`; -1 si no hay más en este archivo.
export function salto(rows, desde, d) {
  const is = inicios(rows)
  const i = d > 0 ? is.find((x) => x > desde) : is.findLast((x) => x < desde)
  return i ?? -1
}
