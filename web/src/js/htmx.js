// htmx + idiomorph con la configuración que exige la CSP (sin eval, sin <style> en línea, sin ejecutar <script> recibidos).
import htmx from 'htmx.org' // web/build.mjs lo resuelve a la mínima oficial
import { soloPaginas } from './paginas.js'

window.htmx = htmx
htmx.config.includeIndicatorStyles = false
htmx.config.allowEval = false
htmx.config.allowScriptTags = false
htmx.config.selfRequestsOnly = true
// Los números de línea no llevan nada de htmx y un archivo largo trae miles: sin esto los prepara uno a uno.
htmx.config.disableSelector += ',a.n[href^="#"]'
// Solo se pinta HTML de jighub. htmx:beforeSwap cubre todo lo que llega a la página (boost, fragmentos, OOB, hx-select);
// el oyente en el destino lo cubre también si alguien lo quitó del documento mientras llegaba la respuesta.
document.addEventListener('htmx:beforeSwap', soloPaginas)
// Lo que cambia el <body> pone su dirección. htmx la decide cuando llega la respuesta, mirando el enlace: si para entonces ya
// no está en la página (el menú de proyectos repide su lista al cerrarse; una lista se refresca sola), dejaba la de antes. Aquí
// se fija al salir la petición. Y gana lo último que se pulsó: la lectura de página anterior, si sigue en camino, se corta.
let viaje
document.addEventListener('htmx:beforeSend', ({ detail }) => {
  detail.target?.addEventListener('htmx:beforeSwap', soloPaginas)
  if (detail.target !== document.body) return
  if (viaje?.readyState < 4) viaje.abort()
  viaje = detail.elt.href && detail.xhr
  detail.etc.push = 'true'
})
// Un enlace que llegó dentro de un trozo (hx-get) cambia de página como cualquier otro: no hereda el destino, el recorte ni el
// hx-push-url de quien lo pidió (basta cortar en el primero). Al pulsar y en captura, antes que htmx: vale para lo repintado.
addEventListener('click', (e) => e.target.closest('a')?.parentElement.closest('[hx-get]')?.setAttribute('hx-disinherit', '*'), true)
htmx.config.globalViewTransitions = true
// Solo se anima el cambio de página (el destino es el <body>). En un cambio parcial, la capa de #contenido se pinta por encima de la
// cabecera mientras dura la animación: al cargar su lista, el menú de proyectos quedaba debajo del texto.
document.addEventListener('htmx:beforeTransition', (e) => e.detail.target !== document.body && e.preventDefault())
// El navegador se salta la transición si la pestaña está oculta o si llega otro cambio encima. El contenido se cambia igual,
// pero htmx no atiende la promesa rechazada y quedaba como error en la consola.
addEventListener('unhandledrejection', (e) => /^Transition was/.test(e.reason?.message) && e.preventDefault())
// La isla Preact es dueña de su DOM y no cabe en una foto del historial: al volver atrás se carga la página entera. Así
// tampoco hay un camino de historial que pinte una respuesta sin pasar por htmx:beforeSwap.
htmx.config.historyCacheSize = 0
htmx.config.refreshOnHistoryMiss = true
// Un formulario que no pasa la validación del servidor responde 422 con la misma página pintada con lo escrito y sus errores:
// se muestra (por defecto htmx descarta los 4xx). Con el resto de los 4xx y 5xx decide envio.js: avisa sin tocar la página.
htmx.config.responseHandling = [
  { code: '204', swap: false },
  { code: '422', swap: true, error: false },
  { code: '[23]..', swap: true },
  { code: '[45]..', swap: false, error: true },
  { code: '...', swap: false },
]
// Los enlaces boosteados no desplazan solos: shell.js sube el contenido cuando cambia la ruta, y cuando solo cambia la consulta (?n=)
// la lista de «Avisos» y los filtros conservan donde estás.
htmx.config.scrollIntoViewOnBoost = false
