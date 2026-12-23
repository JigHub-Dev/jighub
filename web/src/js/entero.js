// «Archivo entero»: las líneas que el diff no trae, puestas como sin cambios entre sus bloques. Sin DOM. Llevan un sexto dato
// (1): no están en el diff, así que no se comentan ni entran en un rango.
import { K } from './dos-columnas.js'

// Por encima de esto no se junta: el diff se queda como llegó.
export const MAX_ENTERO = 20000

export const MAX_BYTES = 4 * 1024 * 1024

// Las líneas del archivo en url, o null si pasa de algún tope: se deja de bajar al pasarse, venga o no con su tamaño. Una
// redirección es la página de entrar, no el archivo.
export async function traeLineas(url, pide = fetch) {
  const r = await pide(url, { credentials: 'same-origin', redirect: 'error' })
  if (!r.ok) throw new Error(String(r.status))
  const lector = r.body?.getReader()
  if (!lector) return lineasDe(await r.text())
  const d = new TextDecoder()
  let texto = ''
  for (let n = 0; ; ) {
    const { done, value } = await lector.read()
    if (done) return lineasDe(texto + d.decode())
    if ((n += value.length) > MAX_BYTES) {
      lector.cancel().catch(() => {})
      return null
    }
    texto += d.decode(value, { stream: true })
  }
}

// El texto del archivo como queda, en líneas; null si pasa del tope.
export function lineasDe(texto) {
  const ls = texto.split('\n')
  if (ls.length && ls[ls.length - 1] === '') ls.pop()
  return ls.length > MAX_ENTERO ? null : ls
}

// raw son las filas del diff y lineas, el archivo como queda. Una fila es [tipo, númeroViejo, númeroNuevo, texto, ...].
export function entero(raw, lineas, tope = Infinity) {
  const out = []
  let o = 1, n = 1 // la siguiente línea de cada lado
  const hasta = (fin) => {
    for (; n < fin && n <= lineas.length; n++, o++) {
      const t = lineas[n - 1]
      out.push([K.ctx, o, n, t.length > tope ? t.slice(0, tope) + '…' : t, undefined, 1])
    }
  }
  for (const r of raw) {
    if (r[0] === K.hunk) {
      hasta(r[2])
      o = r[1]
      n = r[2]
      out.push([K.hunk, r[1], r[2], r[3], 0])
      continue
    }
    out.push(r)
    if (r[0] === K.ctx) (o = r[1] + 1), (n = r[2] + 1)
    else if (r[0] === K.add) n = r[2] + 1
    else if (r[0] === K.del) o = r[1] + 1
  }
  hasta(lineas.length + 1)
  return out
}
