// troncoDe dice qué tronco que no es principal se está mirando, por la dirección: `?tronco=x`, o `x@12` y `x@tip` en la ruta
// de Código, en `?hasta=` y en comparar. La barra de un nombre viaja como «~». El servidor comprueba que exista.
const VISTAS = /^(arbol|archivo|crudo|historia|editar|nuevo|comparar|autoria)$/
const SEGMENTO = /^([^@]+)@(tip|\d+)(\.\.\d+)?$/

export const troncoDe = (ruta, consulta, proyecto) => {
  const q = new URLSearchParams(consulta)
  let nombre = q.get('tronco') || SEGMENTO.exec(q.get('hasta') || '')?.[1]
  if (!nombre && proyecto && ruta.startsWith(proyecto + '/')) {
    const [vista, seg = ''] = ruta.slice(proyecto.length + 1).split('/')
    if (VISTAS.test(vista)) {
      try {
        nombre = SEGMENTO.exec(decodeURIComponent(seg))?.[1]
      } catch {}
    }
  }
  nombre = (nombre || '').replaceAll('~', '/')
  return nombre === 'principal' ? '' : nombre
}
