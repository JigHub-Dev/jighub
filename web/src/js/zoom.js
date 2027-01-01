// Historia con zoom: lo que desplaza es #contenido, no la ventana, y el historial de htmx no guarda la página. Al acercarse se apunta
// la fila en la dirección de la que se sale, para que «atrás» vuelva a ella, y cada nivel nuevo empieza arriba.
const nivel = () => {
  const q = new URLSearchParams(location.search)
  return `${location.pathname} ${q.get('capitulo')} ${q.get('grupo')} ${q.get('p')}`
}
let antes = nivel()

// En captura: antes de que htmx empuje la dirección nueva.
document.addEventListener(
  'click',
  (e) => {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const fila = e.target.closest?.('a.zoom-abrir')?.closest('li[id]')
    if (fila) history.replaceState(history.state, '', `${location.pathname}${location.search}#${fila.id}`)
    antes = nivel()
  },
  true,
)

// «Atrás» recarga la página, y al recargar el navegador no va solo a la fila de la dirección.
const aLaFila = () => {
  const fila = location.hash ? document.getElementById(location.hash.slice(1)) : null
  if (fila?.closest('.zoom')) fila.scrollIntoView({ block: 'center' })
}
if (document.readyState === 'complete') aLaFila()
else addEventListener('load', aLaFila)

document.addEventListener('htmx:pushedIntoHistory', () => {
  const ahora = nivel()
  const c = document.getElementById('contenido')
  if (ahora !== antes && !location.hash && c?.querySelector('.zoom')) c.scrollTop = 0
  antes = ahora
})
