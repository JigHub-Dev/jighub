// La fila de documentos de la portada: al pulsar uno se pide solo su panel, se guarda para no pedirlo otra vez y se cambia
// sin recargar. Sin esto cada enlace abre su página, que es la misma dirección.
const PANEL = '.docs-panel'
const guardados = new Map() // ruta -> HTML del panel
let turno = 0

const rutas = () => new Set([...document.querySelectorAll('.docs-fila a.docs-tab')].map((a) => a.pathname))

async function panelDe(ruta) {
  let html = guardados.get(ruta)
  if (html) return html
  const r = await fetch(ruta, { headers: { 'Jh-Panel': '1' }, credentials: 'same-origin', redirect: 'error' })
  if (!r.ok) throw new Error(String(r.status))
  html = await r.text()
  guardados.set(ruta, html)
  return html
}

function marca(ruta) {
  for (const a of document.querySelectorAll('.docs-fila a.docs-tab')) {
    if (a.pathname === ruta) a.setAttribute('aria-current', 'page')
    else a.removeAttribute('aria-current')
  }
  const mas = document.querySelector('.docs-mas[open]')
  if (mas) mas.open = false
}

async function muestra(url, empuja) {
  const mio = ++turno
  const panel = document.querySelector(PANEL)
  let html
  try {
    html = await panelDe(url.pathname)
  } catch {
    return location.assign(url.href) // que la página diga lo que pasa
  }
  if (mio !== turno || !panel.isConnected) return
  if (empuja) {
    if (!history.state?.doc) history.replaceState({ doc: true }, '')
    history.pushState({ doc: true }, '', url.href)
  }
  window.htmx.swap(panel, html, { swapStyle: 'outerHTML' })
  const nuevo = document.querySelector(PANEL)
  document.title = nuevo.dataset.titulo + (document.title.match(/ [|] [^|]*$/)?.[0] ?? '') // el nombre del sitio se queda
  marca(url.pathname)
  const ancla = url.hash && document.getElementById(decodeURIComponent(url.hash.slice(1)))
  if (ancla) ancla.scrollIntoView()
  else {
    const fila = document.querySelector('.docs-fila')
    if (empuja && fila.getBoundingClientRect().top < 0) fila.scrollIntoView()
  }
  window.jighub?.anuncia(nuevo.querySelector('article')?.getAttribute('aria-label') || document.title)
}

// En la captura: antes de que htmx tome el enlace como una página entera.
document.addEventListener(
  'click',
  (e) => {
    if (e.defaultPrevented || e.button || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    const a = e.target.closest?.('a[href]')
    const panel = document.querySelector(PANEL)
    if (!a || !panel || a.target || !a.closest('.docs-fila, ' + PANEL)) return
    if (a.origin !== location.origin || !rutas().has(a.pathname)) return
    if (a.pathname === panel.dataset.ruta && a.hash) return // un ancla del que se está leyendo
    e.preventDefault()
    e.stopPropagation()
    if (a.pathname === panel.dataset.ruta) return marca(a.pathname)
    guardados.set(panel.dataset.ruta, panel.outerHTML)
    muestra(new URL(a.href), true)
  },
  true,
)

addEventListener('popstate', (e) => {
  if (!e.state?.doc) return
  const panel = document.querySelector(PANEL)
  if (!panel) return location.reload() // se venía de otra página
  if (panel.dataset.ruta !== location.pathname) muestra(new URL(location.href), false)
})

export function montar() {}
export function desmontar() {}
