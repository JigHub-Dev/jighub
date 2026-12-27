// Motivo por línea del diff: qué se pregunta por cada línea, qué se recuerda y cómo se dice. Sin DOM, para poder probarlo.

import { tx } from './idioma.js'
// linea: { tipo: 'add' | 'del' | 'ctx', viejo, nuevo }. La plantilla lleva {path}, {line} y {side}; sin {side} solo sabe de
// líneas añadidas. Las de contexto y las quitadas se preguntan por el lado viejo, con la ruta de antes del renombre.
export function consulta(plantilla, archivo, linea) {
  if (!plantilla || !linea) return null
  const nueva = linea.tipo === 'add'
  const conLado = plantilla.includes('{side}')
  if (!nueva && !conLado) return null
  const ruta = nueva ? archivo.path : archivo.old_path || archivo.path
  const url = plantilla
    .replace('{path}', encodeURIComponent(ruta))
    .replace('{line}', String(nueva ? linea.nuevo : linea.viejo))
    .replace('{side}', nueva ? 'nuevo' : 'viejo')
  // Con {side}, todas las añadidas son del mismo @N (o de la misma propuesta): una sola respuesta para todas. No en una
  // comparación (cada=linea), donde cada una puede ser de un cambio distinto.
  const una = nueva && conLado && !plantilla.includes('cada=linea')
  return { url, clave: una ? plantilla : url, viejo: nueva ? '' : plantilla + '\n' + ruta }
}

// pide(url, signal) devuelve el JSON o lanza { status }. La función devuelta da el cambio de una consulta, o null si no se sabe.
// Un 404 del lado viejo vale para todo el archivo y no se vuelve a preguntar; un fallo pasajero no se recuerda.
export function recuerdaMotivos(pide) {
  const sabidos = new Map()
  const sinViejo = new Set()
  return async (c, signal) => {
    if (sabidos.has(c.url)) return sabidos.get(c.url)
    if (sabidos.has(c.clave)) return sabidos.get(c.clave)
    if (c.viejo && sinViejo.has(c.viejo)) return null
    try {
      const d = await pide(c.url, signal)
      if (!d || typeof (d.propuesta ?? d.tx) !== 'number') return null
      // Con `cada`, la respuesta es solo de la línea preguntada (un cambio de solo formato).
      sabidos.set(d.cada ? c.url : c.clave, d)
      return d
    } catch (e) {
      if (e && e.name === 'AbortError') throw e
      if (e && e.status === 404 && c.viejo) sinViejo.add(c.viejo)
      return null
    }
  }
}

const marca = (tipo) => ({ add: tx('added', 'añadida'), del: tx('removed', 'eliminada'), ctx: tx('unchanged', 'sin cambios') })[tipo]

// El @N que la escribió o, si es de una propuesta que aún no lo tiene, la propuesta.
export const sello = (d) => (d.propuesta ? tx(`Proposal #${d.propuesta}`, `Propuesta #${d.propuesta}`) : `@${d.tx}`)

// Lo que oye quien usa lector de pantalla. n es el número que se ve en la fila.
export const dice = (d, tipo, n) => {
  const origen = d.propuesta
    ? tx(`from proposal #${d.propuesta}, opened by`, `de la propuesta #${d.propuesta}, abierta por`)
    : tx(`written in @${d.tx} by`, `escrita en @${d.tx} por`)
  const salta = d.saltado ? tx(`, skipping @${d.saltado}, formatting only`, `, saltando @${d.saltado}, de solo formato`) : ''
  return `${tx('Line', 'Línea')} ${n}, ${marca(tipo)}: ${origen} ${d.agent || tx('an agent', 'un agente')}${d.motive ? `: ${d.motive}` : ''}${salta}`
}
