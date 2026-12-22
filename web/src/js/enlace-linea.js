// Enlace permanente a líneas de un diff: el fragmento dice el archivo y el tramo, con el lado (n: después del cambio; o:
// antes). Ejemplo: #archivo=src%2Fa.go&linea=n12-n20; sin `linea`, solo abre ese archivo. No viaja al servidor.

export function leeEnlace(hash) {
  if (!hash || hash.length < 2) return null
  const p = new URLSearchParams(hash.slice(1))
  const path = p.get('archivo')
  if (!path) return null
  if (!p.has('linea')) return { path, lado: '', desde: 0, hasta: 0 } // solo el archivo
  const m = /^([no])(\d{1,9})(?:-\1?(\d{1,9}))?$/.exec(p.get('linea'))
  if (!m) return null
  const a = +m[2], b = m[3] ? +m[3] : a
  if (!a || !b) return null
  return { path, lado: m[1], desde: Math.min(a, b), hasta: Math.max(a, b) }
}

export function hashDeEnlace(path, rg) {
  const linea = rg.lado + rg.desde + (rg.hasta > rg.desde ? '-' + rg.lado + rg.hasta : '')
  return '#' + new URLSearchParams({ archivo: path, linea }).toString()
}
