// El color de una línea del diff. El servidor no manda HTML, sino tramos («2k1 4s»: dos caracteres de clave, uno sin color y
// cuatro de cadena) que aquí se vuelven trozos de texto: lo que escribió otra persona nunca se interpreta.
const CLASES = new Set(['k', 'm', 'kt', 'nf', 'nb', 's', 'c', 'o'])

// trozos parte txt en [texto, clase] según sus tramos; lo que sobra o no se entiende sale sin clase. Juntos son siempre txt.
export function trozos(txt, hl) {
  if (!hl) return [[txt, '']]
  const out = []
  let desde = 0
  for (const [, n, c] of hl.matchAll(/(\d+)([a-z]*) ?/g)) {
    if (desde >= txt.length) break
    out.push([txt.slice(desde, desde + +n), CLASES.has(c) ? c : ''])
    desde += +n
  }
  if (desde < txt.length) out.push([txt.slice(desde), ''])
  return out
}

// entre son los trozos, recortados, que caen en [a, b).
export function entre(partes, a, b) {
  const out = []
  let desde = 0
  for (const [t, c] of partes) {
    const hasta = desde + t.length
    if (hasta > a && desde < b) out.push([t.slice(Math.max(0, a - desde), b - desde), c])
    desde = hasta
    if (desde >= b) break
  }
  return out
}
