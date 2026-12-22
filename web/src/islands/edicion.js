// Editor de archivos (internal/web/code_edicion.templ). Sin Preact. El formulario guarda también sin esta isla: aquí solo hay comodidades.
//   - Tab inserta la sangría del archivo (tabulador en Go, Makefile y TSV; cuatro espacios en el resto) y Mayús+Tab la quita.
//     Esc seguido de Tab sale del cuadro, para no atrapar el foco del teclado.
//   - Ctrl+Intro o ⌘+Intro guarda desde cualquier campo.
//   - Avisa antes de salir de la página con texto sin guardar.
//   - Si el servidor contesta con otra página (ocupado), al volver atrás repone lo que se envió.
//   - En un .md (code_readme_editor.templ): vista previa al dejar de escribir, pestañas en pantallas estrechas y bloques en el cursor.

const TABULADOR = /(^|\/)(makefile|gnumakefile|go\.mod|go\.work)$|\.(go|mk|tsv)$/i
const MODIFICADORES = new Set(['Shift', 'Control', 'Alt', 'Meta'])
const montadas = new WeakMap()

const reemplaza = (ta, texto) => {
  // execCommand conserva el historial de deshacer del cuadro; si no existe, se escribe a mano.
  if (document.execCommand && document.execCommand('insertText', false, texto)) return
  ta.setRangeText(texto, ta.selectionStart, ta.selectionEnd, 'end')
  ta.dispatchEvent(new Event('input', { bubbles: true }))
}

const quita = (linea, unidad) => {
  if (linea.startsWith('\t')) return linea.slice(1)
  return linea.replace(unidad === '\t' ? /^ {1,4}/ : new RegExp('^ {1,' + unidad.length + '}'), '')
}

function sangra(ta, quitar, unidad) {
  const { selectionStart: a, selectionEnd: b, value: v } = ta
  if (!quitar && !v.slice(a, b).includes('\n')) return reemplaza(ta, unidad)
  const ini = v.lastIndexOf('\n', a - 1) + 1
  const tope = b > a && v[b - 1] === '\n' ? b - 1 : b
  let fin = v.indexOf('\n', tope)
  if (fin < 0) fin = v.length
  const lineas = v.slice(ini, fin).split('\n')
  const nuevo = lineas.map((l) => (quitar ? quita(l, unidad) : l ? unidad + l : l)).join('\n')
  ta.setSelectionRange(ini, fin)
  reemplaza(ta, nuevo)
  ta.setSelectionRange(ini, ini + nuevo.length)
}

const ES_MD = /\.(md|markdown)$/i
const ES_README = /(^|\/)readme\.(md|markdown)$/i
const ESPERA = 500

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
  let pintado = ES_MD.test(ruta.value.trim()) ? ruta.defaultValue + '\n' + texto.defaultValue : ''
  // Sin sitio en el pintor llega solo el texto (p[data-espera]): cada versión de lo escrito se vuelve a pedir una sola vez.
  let reintentado = ''
  const sinSitio = () => !!salida.querySelector('p[data-espera]')
  if (sinSitio()) [reintentado, pintado] = [pintado, '']

  const pinta = async () => {
    clearTimeout(espera)
    const actual = ruta.value + '\n' + texto.value
    if (!ES_MD.test(ruta.value.trim()) || actual === pintado) return
    if (vuelo) vuelo.abort()
    vuelo = new AbortController()
    estado.textContent = 'Actualizando…'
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
        estado.textContent = j.error || 'No se pudo actualizar la vista previa.'
        return
      }
      salida.innerHTML = await r.text() // saneado en el servidor (internal/md)
      pintado = actual
      estado.textContent = ''
      if (sinSitio() && reintentado !== actual) {
        reintentado = actual
        pintado = ''
        espera = setTimeout(pinta, 2000)
      }
    } catch (e) {
      if (e.name !== 'AbortError') estado.textContent = 'Sin conexión: la vista previa no se actualizó.'
    }
  }

  const ajusta = () => {
    const p = ruta.value.trim()
    const md = ES_MD.test(p)
    raiz.classList.toggle('ed-readme-activo', md)
    pagina.classList.toggle('pagina-doble', md)
    texto.wrap = md ? 'soft' : 'off'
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
  if (readme && texto && ruta) vistaPrevia(form, readme, texto, ruta, signal)
  let enviando = false
  let escapo = false
  const unidad = () => (ruta && TABULADOR.test(ruta.value.trim()) ? '\t' : '    ')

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
    texto.addEventListener(
      'keydown',
      (e) => {
        if (MODIFICADORES.has(e.key)) return
        if (e.key === 'Escape') {
          escapo = true
          return
        }
        if (e.key === 'Tab' && !e.ctrlKey && !e.metaKey && !e.altKey) {
          if (escapo) return // el navegador mueve el foco
          e.preventDefault()
          sangra(texto, e.shiftKey, unidad())
          return
        }
        escapo = false
      },
      { signal },
    )
    texto.addEventListener('blur', () => (escapo = false), { signal })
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
