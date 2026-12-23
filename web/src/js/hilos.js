// Saltar entre los comentarios sin resolver del diff (h, y H hacia atrás), en el orden de la lista de archivos. Sin DOM.

// Los que se pueden señalar en el diff: sin resolver, sobre líneas de la versión que se mira (line 0: el archivo entero, que
// va antes que sus líneas) y de un archivo de `orden`.
export function abiertos(hilos, orden) {
  const en = new Map(orden.map((ruta, i) => [ruta, i]))
  return hilos
    .filter((h) => !h.resolved && !h.outdated && !h.cell && en.has(h.path))
    .map((h) => ({ path: h.path, lado: h.side === 'old' ? 'o' : 'n', n: h.line, i: en.get(h.path) }))
    .sort(compara)
}

// Archivo, línea y, en la misma, antes la de antes del cambio.
const compara = (a, b) => a.i - b.i || a.n - b.n || (a.lado === b.lado ? 0 : a.lado === 'o' ? -1 : 1)

// hilo: el que sigue (d > 0) o precede (d < 0) a `desde` = {path, lado, n}; sin línea, desde el borde del archivo. Null si
// no hay más en esa dirección.
export function hilo(hilos, orden, desde, d) {
  const i = orden.indexOf(desde.path)
  const aqui = { i, n: desde.n ?? (d > 0 ? 0 : Infinity), lado: desde.lado || (d > 0 ? 'o' : 'n') }
  const lista = abiertos(hilos, orden)
  return (d > 0 ? lista.find((h) => compara(h, aqui) > 0) : lista.findLast((h) => compara(h, aqui) < 0)) || null
}
