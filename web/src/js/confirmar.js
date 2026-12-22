// `hx-confirm` en un botón de envío: htmx solo lo lee en el elemento que hace la petición (con hx-boost, el formulario), así que
// sin esto «Borrar», «Quitar» o «Rotar» se enviaban sin preguntar. Se pregunta en la captura del envío, antes de htmx y del
// navegador. A un botón con su propio hx-get/post/… ya le pregunta htmx.

const PROPIOS = '[hx-get],[hx-post],[hx-put],[hx-patch],[hx-delete]'

export function confirmaEnvio(evento, pregunta) {
  const boton = evento.submitter
  const texto = boton?.getAttribute('hx-confirm')
  if (!texto || boton.matches(PROPIOS)) return
  if (!pregunta(texto)) {
    evento.preventDefault()
    evento.stopImmediatePropagation()
  }
}

if (typeof document !== 'undefined') document.addEventListener('submit', (e) => confirmaEnvio(e, (t) => window.confirm(t)), true)
