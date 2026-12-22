// Un secreto que se enseña una sola vez (data-secreto): se sube a la vista y el foco va a su título. El lector de pantalla
// anuncia el título y la nota de la caja, no el secreto. Devuelve si había uno por enseñar.
export function muestraSecreto(doc) {
  const caja = doc.querySelector('[data-secreto]:not([data-secreto-visto])')
  const titulo = caja?.querySelector('h2')
  if (!titulo) return false
  caja.setAttribute('data-secreto-visto', '')
  const nota = caja.querySelector('.flash p')
  if (nota) {
    nota.id = 'secreto-nota'
    titulo.setAttribute('aria-describedby', nota.id)
  }
  titulo.tabIndex = -1
  caja.scrollIntoView({ block: 'start' })
  titulo.focus({ preventScroll: true })
  return true
}
