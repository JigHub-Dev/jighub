// «Lo que se vio»: lo que un formulario manda o aplica no cambia bajo quien lo tiene delante.

const accion = (nodo) => nodo.querySelector('form')?.getAttribute('action')

// Lo usa morph.js. Lo marcado con data-visto no se funde mientras sea de lo mismo: el formulario de «Unir» sigue diciendo y
// mandando la versión que había cuando se pintó. Con data-avisa (una sugerencia), si además su acción ya es otra (otra revisión
// del comentario u otra versión de la propuesta) queda data-cambio, y vivo.js ofrece «Actualizar».
export const conservaVisto = (viejo, nuevo) => {
  if (viejo.dataset?.visto === undefined || viejo.dataset.visto !== nuevo.dataset?.visto) return false
  if (viejo.dataset.avisa !== undefined) {
    if (accion(viejo) === accion(nuevo)) delete viejo.dataset.cambio
    else viejo.dataset.cambio = ''
  }
  return true
}

// Lo mismo para la isla del diff, que recibe cada comentario como HTML: verdadero si los dos se pueden aplicar y ya no es lo mismo.
const aplicables = (html) => (html || '').match(/action="[^"]*\/sugerencia\/[^"]*"/g)?.join(' ') || ''
export const cambiaSugerencia = (visto, ahora) => {
  const a = aplicables(visto)
  const b = aplicables(ahora)
  return a !== '' && b !== '' && a !== b
}

// La versión de una propuesta se anota como vista solo si se pintó: con la pestaña a la vista y la isla todavía en la página
// (quien navegó a otra con la pestaña oculta no vio nada). Devuelve cómo dejar de esperar.
export const alPintar = (el, doc, anota) => {
  const marca = () => {
    if (el.isConnected && doc.visibilityState === 'hidden') return
    doc.removeEventListener('visibilitychange', marca)
    if (el.isConnected) anota()
  }
  const suelta = () => doc.removeEventListener('visibilitychange', marca)
  doc.addEventListener('visibilitychange', marca)
  marca()
  return suelta
}
