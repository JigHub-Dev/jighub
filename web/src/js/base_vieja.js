// El aviso de un texto escrito sobre una revisión anterior que se va a guardar sobre la nueva. Lo ponen envio.js (borrador repuesto)
// y vivo.js («Actualizar»), una sola vez por campo.
import { tx } from './idioma.js'

// Es una función para que el idioma se mire al avisar, no al cargar.
const textoDelAviso = () => tx('This draft was written on an earlier version of the text. Compare it with the current one: saving replaces it.', 'Este borrador se escribió sobre una versión anterior del texto. Compáralo con el actual: al guardar lo reemplazas.')

export function avisaBaseVieja(t, doc = document) {
  const texto = textoDelAviso()
  if (t.previousElementSibling?.textContent === texto) return
  const p = doc.createElement('p')
  p.className = 'prop-alerta'
  p.setAttribute('role', 'status')
  p.textContent = texto
  t.before(p)
}
