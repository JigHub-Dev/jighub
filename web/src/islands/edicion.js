// Editor de archivos (internal/web/code_edicion.templ). Sin Preact. El formulario guarda también sin esta isla: aquí solo hay comodidades.
//   - Las teclas de escribir código, buscar y reemplazar e ir a una línea están en teclas.js. Con «#L12» abre en esa línea.
//   - Ctrl+Intro o ⌘+Intro guarda desde cualquier campo.
//   - Avisa antes de salir de la página con texto sin guardar.
//   - Si el servidor contesta con otra página (ocupado), al volver atrás repone lo que se envió.
//   - En .md, .csv, .tsv, .geojson y .ipynb (code_readme_editor.templ): vista previa al dejar de escribir y pestañas en
//     pantallas estrechas; en .md, además, bloques en el cursor.
//   - En un .ipynb, edición por celdas (cuaderno.js).
//   - Color de sintaxis mientras se escribe (editor-color.js).

import { tx } from '../js/idioma.js'
import { montaCeldas } from './cuaderno.js'
import { montaColor } from './editor-color.js'
import { montaEditorconfig } from './editorconfig.js'
import { montaImagenes } from './imagenes.js'
import { montaPlantillas } from './plantillas.js'
import { irALinea, montaBarra, montaNumeros, reemplaza, teclas } from './teclas.js'
import { montar as montaMapa, desmontar as desmontaMapa } from './mapa.js'

const montadas = new WeakMap()

const ES_MD = /\.(md|markdown|mdown|mdwn|mkd|mkdn|mkdown|mdx|rmd|qmd)$/i
const ES_README = /(^|\/)readme\.(md|markdown)$/i
const ESPERA = 500
export const TOPE_VISTA = 512 * 1024 // el del servidor (code_vista_previa.go)

// claseVista repite previewKind (code_vista_previa.go): qué vista previa tiene una ruta.
export function claseVista(ruta) {
  const p = ruta.trim().toLowerCase()
  if (ES_MD.test(p) || /\.(rst|adoc|asciidoc|org)$/.test(p)) return 'md'
  if (p.endsWith('.csv') || p.endsWith('.tsv')) return 'tabla'
  if (p.endsWith('.geojson') || p.endsWith('.topojson')) return 'mapa'
  return p.endsWith('.ipynb') ? 'cuaderno' : ''
}

// Separa el bloque del texto de alrededor con una línea en blanco: sin ella el markdown lo pega al párrafo vecino.
function insertaBloque(ta, bloque) {
  ta.focus()
  const antes = ta.value.slice(0, ta.selectionStart)
  const despues = ta.value.slice(ta.selectionEnd)
  const ini = !antes || antes.endsWith('\n\n') ? '' : antes.endsWith('\n') ? '\n' : '\n\n'
  const fin = !despues ? '\n' : despues.startsWith('\n\n') ? '' : despues.startsWith('\n') ? '\n' : '\n\n'
  reemplaza(ta, ini + bloque + fin)
}

function vistaPrevia(form, raiz, texto, ruta, signal) {
  const salida = raiz.querySelector('[data-vista-salida]')
  const estado = raiz.querySelector('[data-vista-estado]')
  const bloques = raiz.querySelector('[data-bloques]')
  const conmutador = raiz.querySelector('[data-conmutador]')
  const plantillas = raiz.querySelector('[data-plantillas]')
  const pagina = form.closest('.pagina-edicion')
  raiz.querySelector('[data-vista-enviar]').hidden = true
  bloques.hidden = false
  conmutador.hidden = false
  let espera = 0
  let vuelo = null
  // Lo que ya está pintado: el servidor manda la primera vista, de lo que él puso en los campos (no de lo que conserva.js repuso).
  let pintado = claseVista(ruta.value) ? ruta.defaultValue + '\n' + texto.defaultValue : ''
  // Sin sitio en el pintor llega solo el texto (p[data-espera]): cada versión de lo escrito se vuelve a pedir una sola vez.
  let reintentado = ''
  const sinSitio = () => !!salida.querySelector('p[data-espera]')
  if (sinSitio()) [reintentado, pintado] = [pintado, '']

  // El dibujo de un .geojson se acerca y se desplaza con la misma isla que la página del archivo.
  let mapa = null
  const montaDibujo = () => {
    mapa = salida.querySelector('[data-island=mapa]')
    if (!mapa) return
    mapa.dataset.montada = '1'
    montaMapa(mapa)
  }
  const quitaDibujo = () => {
    if (mapa) desmontaMapa(mapa)
    mapa = null
  }

  const pinta = async () => {
    clearTimeout(espera)
    const actual = ruta.value + '\n' + texto.value
    if (!claseVista(ruta.value) || actual === pintado) return
    if (vuelo) vuelo.abort()
    if (texto.value.length > TOPE_VISTA) {
      estado.textContent = tx('Over 512 KiB: the preview doesn’t update.', 'Pasa de 512 KiB: la vista previa no se actualiza.')
      return
    }
    vuelo = new AbortController()
    estado.textContent = tx('Updating…', 'Actualizando…')
    try {
      const r = await fetch(raiz.dataset.vistaUrl, {
        method: 'POST',
        headers: { Accept: 'text/html, application/json' },
        body: new URLSearchParams({ base: form.elements.base.value, ruta: ruta.value, contenido: texto.value }),
        signal: vuelo.signal,
        redirect: 'error',
      })
      if (!r.ok || !r.headers.get('Content-Type')?.startsWith('text/html')) {
        const j = await r.json().catch(() => ({}))
        estado.textContent = j.error || tx('The preview couldn’t be updated.', 'No se pudo actualizar la vista previa.')
        return
      }
      const html = await r.text() // saneado en el servidor (internal/md y los visores)
      quitaDibujo()
      salida.innerHTML = html
      montaDibujo()
      pintado = actual
      estado.textContent = ''
      if (sinSitio() && reintentado !== actual) {
        reintentado = actual
        pintado = ''
        espera = setTimeout(pinta, 2000)
      }
    } catch (e) {
      if (e.name !== 'AbortError') estado.textContent = tx('No connection: the preview didn’t update.', 'Sin conexión: la vista previa no se actualizó.')
    }
  }

  const ajusta = () => {
    const p = ruta.value.trim()
    const clase = claseVista(p)
    const md = ES_MD.test(p) // las ayudas de escribir son de Markdown: un .rst o un .adoc solo tienen vista previa
    raiz.classList.toggle('ed-readme-activo', !!clase)
    raiz.classList.toggle('ed-md', md)
    pagina.classList.toggle('pagina-doble', !!clase)
    texto.wrap = clase === 'md' ? 'soft' : 'off'
    const nueva = raiz.dataset.modo === 'crear' && (!p || p.endsWith('/'))
    plantillas.hidden = !!texto.value.trim() || !(nueva || ES_README.test(p))
    clearTimeout(espera)
    espera = setTimeout(pinta, ESPERA)
  }
  texto.addEventListener('input', ajusta, { signal })
  ruta.addEventListener('input', ajusta, { signal })

  raiz.addEventListener(
    'click',
    (e) => {
      const bloque = e.target.closest('[data-bloque]')
      if (bloque) return insertaBloque(texto, bloque.dataset.bloque)
      const ver = e.target.closest('[data-ver-boton]')
      if (ver) {
        raiz.dataset.ver = ver.dataset.verBoton
        for (const b of conmutador.querySelectorAll('button')) b.setAttribute('aria-pressed', String(b === ver))
        if (raiz.dataset.ver === 'vista') pinta()
        return
      }
      // Un enlace de la vista previa se abre aparte, para no perder lo escrito.
      const a = e.target.closest('[data-vista-salida] a[href]')
      if (a && !a.getAttribute('href').startsWith('#')) a.target = '_blank'
    },
    { signal },
  )
  signal.addEventListener('abort', () => {
    quitaDibujo()
    clearTimeout(espera)
    if (vuelo) vuelo.abort()
  })
  ajusta()
}

export function montar(el) {
  const form = el.closest('form[data-edicion-form]')
  if (!form || montadas.has(el)) return
  const ac = new AbortController()
  montadas.set(el, ac)
  const { signal } = ac
  const texto = form.querySelector('[data-edicion-texto]')
  const ruta = form.querySelector('[data-edicion-ruta]')
  const ayuda = form.querySelector('[data-edicion-teclas]')
  const guardar = form.querySelector('[data-edicion-guardar]')
  if (ayuda) ayuda.hidden = false
  const readme = form.querySelector('[data-readme]')
  if (texto && ruta) montaCeldas(texto, ruta, signal)
  if (readme && texto && ruta) vistaPrevia(form, readme, texto, ruta, signal)
  let enviando = false

  form.addEventListener(
    'keydown',
    (e) => {
      if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && guardar) {
        e.preventDefault()
        form.requestSubmit(guardar)
      }
    },
    { signal },
  )
  form.addEventListener('submit', () => (enviando = true), { signal })

  if (texto) {
    const nombre = () => ruta?.value || ''
    teclas(texto, nombre, signal)
    const repinta = montaBarra(texto, nombre, signal)
    montaNumeros(texto, signal)
    if (ruta) montaPlantillas(texto, ruta, signal)
    if (ruta) montaImagenes(form, texto, ruta, signal)
    if (ruta) montaEditorconfig(texto, ruta, form.getAttribute('action').replace(/\/editar$/, ''), repinta, signal, null, JSON.parse(form.dataset.sinEditorconfig || 'null'))
    if (ruta) montaColor(texto, ruta, form.getAttribute('action').replace(/\/editar$/, '/color-archivo'), signal)
    const linea = /^#L(\d+)/.exec(location.hash)
    if (linea && !texto.closest('.campo').hidden) irALinea(texto, Number(linea[1]))
    window.addEventListener(
      'beforeunload',
      (e) => {
        if (enviando || !texto.isConnected || texto.value === texto.defaultValue) return
        e.preventDefault()
        e.returnValue = ''
      },
      { signal },
    )
  }
}

export function desmontar(el) {
  const ac = montadas.get(el)
  if (ac) ac.abort()
  montadas.delete(el)
}
