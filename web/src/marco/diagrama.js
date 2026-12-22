// Lo que corre dentro del marco aislado de un diagrama (internal/web/marco.go): recibe el texto y los colores por
// postMessage, dibuja con Mermaid y devuelve el alto. No tiene red, cookies ni acceso a la página de fuera.
const caja = document.getElementById('d')
const FUENTE = 'system-ui, -apple-system, "Segoe UI", sans-serif'
// Para caber, el dibujo se encoge hasta esta fracción de su tamaño; más allá no se lee y es mejor desplazarlo de lado.
const ENCOGE = 0.55
// Variable de Mermaid: token de jighub cuyo color usa (la lista de tokens la manda web/src/islands/diagrama.js).
const VARIABLES = {
  background: 'sup-panel', primaryColor: 'accion-suave', primaryTextColor: 'texto', primaryBorderColor: 'accion',
  secondaryColor: 'sup-panel-2', tertiaryColor: 'sup-lienzo', lineColor: 'texto-3', textColor: 'texto',
  noteBkgColor: 'aviso-fondo', noteTextColor: 'texto', noteBorderColor: 'borde-fuerte',
  // Los sectores de un gráfico de torta, que Mermaid derivaría del color principal (casi blanco), con su texto encima.
  pie1: 'accion', pie2: 'ok-texto', pie3: 'aviso-texto', pie4: 'peligro-texto', pie5: 'info-texto', pie6: 'texto-3',
  pieSectionTextColor: 'sup-panel', pieStrokeColor: 'sup-panel', pieOuterStrokeColor: 'borde-fuerte',
}

let pedido = null
let ocupado = false
let serie = 0
let ancho = innerWidth

const alPadre = (mensaje) => parent.postMessage(mensaje, '*')

const ajusta = () => {
  const svg = caja.querySelector('svg')
  if (!svg) return
  const natural = svg.viewBox.baseVal?.width || svg.getBoundingClientRect().width
  svg.removeAttribute('height')
  svg.style.maxWidth = 'none'
  svg.style.width = Math.min(natural, Math.max(caja.clientWidth, natural * ENCOGE)) + 'px'
  svg.style.height = 'auto'
  alPadre({ tipo: 'alto', alto: document.body.getBoundingClientRect().height })
}

const pinta = async () => {
  if (ocupado) return
  ocupado = true
  while (pedido) {
    const { texto, colores, oscuro } = pedido
    pedido = null
    const variables = { darkMode: oscuro, pieOpacity: '1' }
    for (const [nombre, token] of Object.entries(VARIABLES)) variables[nombre] = colores[token]
    try {
      document.documentElement.style.colorScheme = oscuro ? 'dark' : 'light'
      window.mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', suppressErrorRendering: true, theme: 'base', themeVariables: variables, fontFamily: FUENTE })
      const { svg } = await window.mermaid.render('jh' + ++serie, texto)
      caja.innerHTML = svg
      ajusta()
    } catch {
      alPadre({ tipo: 'error' })
    }
  }
  ocupado = false
}

addEventListener('message', (e) => {
  if (e.source !== parent || e.data?.tipo !== 'dibuja') return
  pedido = e.data
  pinta()
})
// El alto del marco lo cambia la página de fuera: solo un cambio de ancho obliga a ajustar.
addEventListener('resize', () => {
  if (innerWidth === ancho) return
  ancho = innerWidth
  ajusta()
})
alPadre({ tipo: 'listo' })
