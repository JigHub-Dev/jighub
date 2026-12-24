// El aviso de un texto escrito sobre una revisión anterior que se va a guardar sobre la nueva. Lo ponen envio.js (borrador repuesto)
// y vivo.js («Actualizar»), una sola vez por campo.
export const AVISO_BASE_VIEJA =
  'Este borrador se escribió sobre una versión anterior del texto. Compáralo con el actual: al guardar lo reemplazas.'

export function avisaBaseVieja(t, doc = document) {
  if (t.previousElementSibling?.textContent === AVISO_BASE_VIEJA) return
  const p = doc.createElement('p')
  p.className = 'prop-alerta'
  p.setAttribute('role', 'status')
  p.textContent = AVISO_BASE_VIEJA
  t.before(p)
}
