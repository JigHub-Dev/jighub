// Gestor de los diagramas Mermaid. Cada uno se dibuja en un marco aislado con su propia CSP (internal/web/marco.go), que se
// crea cuando el diagrama se acerca a la vista. Hasta que el marco devuelve su alto, y si algo falla, se lee el texto del
// bloque; una vez dibujado, el texto queda en un desplegable.
import { tx } from '../js/idioma.js'

const MARCO = '/static/marco/diagrama'
const ESPERA_MS = 30000
const ALTO_MAXIMO = 6000

// Los colores del tema son light-dark(oklch(…)) y Mermaid solo entiende #rrggbb: los resuelve el navegador sobre un píxel.
const lienzo = document.createElement('canvas').getContext('2d', { willReadFrequently: true })
// Los tokens que el marco pide para sus colores (web/src/marco/diagrama.js dice cuál va a qué).
const TOKENS = 'sup-panel sup-panel-2 sup-lienzo accion accion-suave texto texto-3 borde-fuerte aviso-fondo aviso-texto ok-texto peligro-texto info-texto'.split(' ')
const tema = () => {
  const sonda = document.body.appendChild(document.createElement('span'))
  const t = document.documentElement.dataset.tema
  const oscuro = t ? t === 'oscuro' : matchMedia('(prefers-color-scheme: dark)').matches
  const colores = {}
  for (const token of TOKENS) {
    sonda.style.color = `var(--${token})`
    lienzo.fillStyle = getComputedStyle(sonda).color
    lienzo.fillRect(0, 0, 1, 1)
    const [r, g, b] = lienzo.getImageData(0, 0, 1, 1).data
    colores[token] = '#' + [r, g, b].map((v) => v.toString(16).padStart(2, '0')).join('')
  }
  sonda.remove()
  return { oscuro, colores }
}

const marcos = () => [...document.querySelectorAll('iframe.diagrama-marco')].filter((m) => m.jh)
// El marco tiene un origen opaco: no hay origen que nombrar. Lo que se envía es el texto que ya está a la vista.
const envia = (marco) => marco.contentWindow.postMessage({ tipo: 'dibuja', texto: marco.jh.texto, ...tema() }, '*')

const bloqueDe = (figura) => figura.querySelector('.bloque-copiable') || figura.querySelector('pre')

const muestra = (marco, alto) => {
  clearTimeout(marco.jh.reloj)
  marco.height = Math.ceil(Math.min(alto, ALTO_MAXIMO))
  const { figura } = marco.jh
  if (figura.dataset.diagrama === 'dibujado') return
  figura.dataset.diagrama = 'dibujado'
  const desplegable = document.createElement('details')
  desplegable.className = 'diagrama-texto'
  const resumen = document.createElement('summary')
  resumen.textContent = tx('Show the diagram source', 'Ver el texto del diagrama')
  desplegable.append(resumen, bloqueDe(figura))
  figura.append(desplegable)
}

const falla = (marco) => {
  clearTimeout(marco.jh.reloj)
  const { figura } = marco.jh
  figura.dataset.diagrama = 'fallo'
  marco.remove()
  const nota = document.createElement('p')
  nota.className = 'diagrama-fallo'
  nota.textContent = tx('The diagram couldn’t be drawn. Here’s its source.', 'No se pudo dibujar el diagrama. Este es su texto.')
  const desplegable = figura.querySelector('.diagrama-texto')
  const bloque = bloqueDe(figura)
  desplegable?.remove()
  figura.append(bloque, nota)
}

const crea = (figura) => {
  const marco = document.createElement('iframe')
  marco.className = 'diagrama-marco'
  marco.setAttribute('sandbox', 'allow-scripts')
  marco.referrerPolicy = 'no-referrer'
  marco.title = tx('Diagram (mermaid). Its source is below.', 'Diagrama (mermaid). Su texto está debajo.')
  marco.src = MARCO
  marco.jh = { figura, texto: figura.querySelector('code.language-mermaid').textContent, reloj: setTimeout(() => falla(marco), ESPERA_MS) }
  figura.querySelector('figcaption')?.after(marco)
}

// scrollMargin: lo que se desplaza es <main>, no la ventana.
const vista = new IntersectionObserver(
  (entradas) => {
    for (const e of entradas) {
      if (!e.isIntersecting) continue
      vista.unobserve(e.target)
      crea(e.target)
    }
  },
  { rootMargin: '600px', scrollMargin: '600px' },
)

addEventListener('message', (e) => {
  if (e.origin !== 'null' || !e.data) return
  const marco = marcos().find((m) => m.contentWindow === e.source)
  if (!marco) return
  const { tipo, alto } = e.data
  if (tipo === 'listo') envia(marco)
  else if (tipo === 'alto' && alto > 0) muestra(marco, alto)
  else if (tipo === 'error') falla(marco)
})

const repinta = () => marcos().forEach(envia)
new MutationObserver(repinta).observe(document.documentElement, { attributeFilter: ['data-tema'] })
matchMedia('(prefers-color-scheme: dark)').addEventListener('change', repinta)

export const dibuja = () => {
  for (const figura of document.querySelectorAll('figure.diagrama:not([data-diagrama])')) {
    if (!figura.querySelector('figcaption') || !figura.querySelector('code.language-mermaid')) continue
    figura.dataset.diagrama = 'pendiente'
    vista.observe(figura)
  }
}
