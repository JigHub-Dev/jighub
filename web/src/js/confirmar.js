import { preguntaPorBoton } from './pregunta.js'

// `hx-confirm` en un botón de envío: htmx solo lo lee en el elemento que hace la petición (con hx-boost, el formulario), así que
// sin esto «Borrar», «Quitar» o «Rotar» se enviaban sin preguntar. Se para en la captura del envío, antes de htmx y del
// navegador, y si la respuesta es sí se envía otra vez con el mismo botón. A un botón con su propio hx-get/post/… le pregunta
// htmx, con el mismo diálogo (confirmaHtmx).

const PROPIOS = '[hx-get],[hx-post],[hx-put],[hx-patch],[hx-delete]'
const contestados = new WeakSet()

export async function confirmaEnvio(evento, pregunta) {
  const boton = evento.submitter
  const texto = boton?.getAttribute('hx-confirm')
  if (!texto || boton.matches(PROPIOS)) return
  if (contestados.delete(boton)) return
  evento.preventDefault()
  evento.stopImmediatePropagation()
  const formulario = evento.target
  if (!(await pregunta(texto, boton)) || !boton.isConnected) return
  contestados.add(boton)
  formulario.requestSubmit(boton)
  contestados.delete(boton) // si la validación del navegador lo paró, la próxima vez se pregunta otra vez
}

export async function confirmaHtmx(evento, pregunta) {
  const { question, elt, issueRequest } = evento.detail
  if (!question) return
  evento.preventDefault()
  if (await pregunta(question, elt)) issueRequest(true)
}

if (typeof document !== 'undefined') {
  document.addEventListener('submit', (e) => confirmaEnvio(e, preguntaPorBoton), true)
  document.addEventListener('htmx:confirm', (e) => confirmaHtmx(e, preguntaPorBoton))
}
