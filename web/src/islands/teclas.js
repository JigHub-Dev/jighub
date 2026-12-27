// Escribir código en los cuadros del editor (edicion.js, cuaderno.js y varios.js): sangría como la del archivo, Intro que la
// conserva, comentar líneas, buscar y reemplazar, ir a una línea y saber dónde está el cursor. Todo pasa en el navegador.

import { tx, txn } from '../js/idioma.js'

export const TABULADOR = /(^|\/)(makefile|gnumakefile|go\.mod|go\.work)$|\.(go|mk|tsv)$/i
const PROSA = /\.(md|markdown|txt|csv|tsv)$/i
const MODIFICADORES = new Set(['Shift', 'Control', 'Alt', 'Meta'])
const LINEAS_MIRADAS = 2000
export const TOPE_COINCIDENCIAS = 10000

// reemplaza escribe sobre la selección conservando el historial de deshacer del cuadro.
export const reemplaza = (ta, texto) => {
  // execCommand conserva el historial; si no existe, se escribe a mano.
  if (document.execCommand && document.execCommand('insertText', false, texto)) return
  ta.setRangeText(texto, ta.selectionStart, ta.selectionEnd, 'end')
  ta.dispatchEvent(new Event('input', { bubbles: true }))
}

// unidadDe es un nivel de sangría: el que ya usa el archivo y, si no se nota, el de su tipo.
export function unidadDe(texto, ruta = '') {
  const p = ruta.trim()
  if (TABULADOR.test(p)) return '\t'
  const saltos = new Map()
  let tabuladas = 0
  let espaciadas = 0
  let antes = 0
  for (const l of texto.split('\n', LINEAS_MIRADAS)) {
    if (!l.trim()) continue
    if (l[0] === '\t') {
      tabuladas++
      continue
    }
    const n = l.length - l.replace(/^ +/, '').length
    if (n) espaciadas++
    const d = Math.abs(n - antes) // un salto de 1 es la alineación de un comentario, no un nivel
    if (d > 1 && d <= 8) saltos.set(d, (saltos.get(d) || 0) + 1)
    antes = n
  }
  if (tabuladas > espaciadas) return '\t'
  const [mejor] = [...saltos].sort((a, b) => b[1] - a[1] || a[0] - b[0])
  return ' '.repeat(mejor ? mejor[0] : /\.(ya?ml|json)$/i.test(p) ? 2 : 4)
}

// unidadDeCuadro es la sangría con la que se escribe en el cuadro: la elegida en la barra; si no, la del .editorconfig
// (editorconfig.js); si no dice, la del archivo.
export function unidadDeCuadro(ta, ruta = '') {
  const { sangria, ecEstilo, ecAncho } = ta.dataset || {}
  if (sangria === 'tab') return '\t'
  if (Number(sangria)) return ' '.repeat(Number(sangria))
  if (ecEstilo === 'tab') return '\t'
  const vista = unidadDe(ta.value, ruta)
  if (!Number(ecAncho)) return ecEstilo === 'space' && vista === '\t' ? '    ' : vista
  return !ecEstilo && vista === '\t' ? '\t' : ' '.repeat(Number(ecAncho))
}

const quita = (linea, unidad) => {
  if (linea.startsWith('\t')) return linea.slice(1)
  return linea.replace(unidad === '\t' ? /^ {1,4}/ : new RegExp('^ {1,' + unidad.length + '}'), '')
}

// bloque son las líneas enteras que toca la selección.
function bloque({ selectionStart: a, selectionEnd: b, value: v }) {
  const ini = v.lastIndexOf('\n', a - 1) + 1
  const tope = b > a && v[b - 1] === '\n' ? b - 1 : b
  let fin = v.indexOf('\n', tope)
  if (fin < 0) fin = v.length
  return [ini, fin]
}

const cambiaBloque = (ta, fn) => {
  const [ini, fin] = bloque(ta)
  const viejo = ta.value.slice(ini, fin)
  const nuevo = fn(viejo.split('\n')).join('\n')
  if (nuevo === viejo) return
  ta.setSelectionRange(ini, fin)
  reemplaza(ta, nuevo)
  ta.setSelectionRange(ini, ini + nuevo.length)
}

export function sangra(ta, quitar, unidad) {
  const { selectionStart: a, selectionEnd: b, value: v } = ta
  if (!quitar && !v.slice(a, b).includes('\n')) return reemplaza(ta, unidad)
  cambiaBloque(ta, (lineas) => lineas.map((l) => (quitar ? quita(l, unidad) : l ? unidad + l : l)))
}

// saltoDeLinea es lo que escribe Intro en la posición a: {texto, cursor}, o null si basta con el Intro del navegador.
export function saltoDeLinea(v, a, unidad, ruta = '') {
  const antes = v.slice(v.lastIndexOf('\n', a - 1) + 1, a)
  const sangria = /^[ \t]*/.exec(antes)[0]
  const ultimo = antes.trimEnd().slice(-1)
  const abre = !PROSA.test(ruta) && !!ultimo && ('{[('.includes(ultimo) || (ultimo === ':' && /\.(py|ya?ml)$/i.test(ruta)))
  if (!sangria && !abre) return null
  const texto = '\n' + sangria + (abre ? unidad : '')
  // Entre una llave y su cierre, el cierre baja a su propia línea.
  const cierre = { '{': '}', '[': ']', '(': ')' }[ultimo]
  const parte = abre && !!cierre && v[a] === cierre
  return { texto: parte ? texto + '\n' + sangria : texto, cursor: texto.length }
}

const COMENTARIOS = [
  [/\.(go|js|jsx|mjs|cjs|ts|tsx|java|c|h|cc|cpp|hpp|cs|rs|swift|kt|scala|dart|proto|php)$|(^|\/)go\.(mod|work)$/i, ['//']],
  [/\.(py|sh|bash|zsh|rb|ya?ml|toml|r|pl|mk|conf|ini|env|tf|gitignore|dockerignore|jigignore)$|(^|\/)(makefile|gnumakefile|dockerfile)$/i, ['#']],
  [/\.(sql|lua|hs|elm)$/i, ['--']],
  [/\.(css|scss|less)$/i, ['/*', '*/']],
  [/\.(html?|xml|svg|md|markdown|vue|svelte)$/i, ['<!--', '-->']],
]

export const marcaDe = (ruta) => COMENTARIOS.find(([re]) => re.test(ruta.trim()))?.[1] || null

// alternaComentario comenta las líneas; si todas las que dicen algo ya lo están, las descomenta.
export function alternaComentario(lineas, [abre, cierra = '']) {
  const con = lineas.filter((l) => l.trim())
  if (!con.length) return lineas
  if (con.every((l) => l.trim().startsWith(abre) && l.trim().endsWith(cierra)))
    return lineas.map((l) => {
      if (!l.trim()) return l
      const i = l.indexOf(abre)
      let resto = l.slice(i + abre.length).replace(/^ /, '')
      if (cierra) resto = resto.slice(0, resto.lastIndexOf(cierra)).replace(/ $/, '')
      return l.slice(0, i) + resto
    })
  const sangria = con.reduce((m, l) => Math.min(m, l.length - l.trimStart().length), Infinity)
  return lineas.map((l) => (l.trim() ? l.slice(0, sangria) + abre + ' ' + l.slice(sangria) + (cierra ? ' ' + cierra : '') : l))
}

// teclas da a un cuadro Tab y Mayús+Tab, Intro con sangría y ⌘/Ctrl+/ para comentar. Esc y después Tab sale del cuadro, para
// no atrapar el foco del teclado. ruta() es el archivo que se está escribiendo.
export function teclas(ta, ruta, signal) {
  let escapo = false
  const unidad = () => unidadDeCuadro(ta, ruta())
  ta.addEventListener(
    'keydown',
    (e) => {
      if (MODIFICADORES.has(e.key) || e.isComposing || e.keyCode === 229) return
      if (e.key === 'Escape') {
        escapo = true
        return
      }
      const orden = e.ctrlKey || e.metaKey
      if (e.key === 'Tab' && !orden && !e.altKey) {
        if (escapo) return // el navegador mueve el foco
        e.preventDefault()
        sangra(ta, e.shiftKey, unidad())
        return
      }
      escapo = false
      if (e.key === 'Enter' && !orden && !e.altKey && !e.shiftKey && !ta.readOnly) {
        const s = saltoDeLinea(ta.value, ta.selectionStart, unidad(), ruta())
        if (!s) return
        e.preventDefault()
        const ini = ta.selectionStart
        reemplaza(ta, s.texto)
        ta.setSelectionRange(ini + s.cursor, ini + s.cursor)
        return
      }
      const marca = e.key === '/' && orden && !e.altKey && marcaDe(ruta())
      if (marca) {
        e.preventDefault()
        cambiaBloque(ta, (l) => alternaComentario(l, marca))
      }
    },
    { signal },
  )
  ta.addEventListener('blur', () => (escapo = false), { signal })
}

// ---------- buscar, reemplazar e ir a una línea ----------

const patron = (aguja, mayus) => new RegExp(aguja.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), mayus ? 'g' : 'gi')

export function coincidencias(texto, aguja, mayus) {
  const fuera = []
  if (!aguja) return fuera
  for (const m of texto.matchAll(patron(aguja, mayus))) {
    fuera.push(m.index)
    if (fuera.length === TOPE_COINCIDENCIAS) break
  }
  return fuera
}

export function reemplazaTodo(texto, aguja, nuevo, mayus) {
  let n = 0
  if (aguja) texto = texto.replace(patron(aguja, mayus), () => (n++, nuevo)) // con función: «$&» se escribe tal cual
  return { texto, n }
}

export function posicion(texto, i) {
  let linea = 1
  let ini = 0
  for (let j = texto.indexOf('\n'); j >= 0 && j < i; j = texto.indexOf('\n', j + 1)) {
    linea++
    ini = j + 1
  }
  return { linea, col: i - ini + 1 }
}

export function inicioDeLinea(texto, n) {
  let i = 0
  for (; n > 1; n--) {
    const j = texto.indexOf('\n', i)
    if (j < 0) break
    i = j + 1
  }
  return i
}

export const nombreUnidad = (u) => (u === '\t' ? tx('tab', 'tabulador') : txn(u.length, ['%s space', '%s spaces'], ['%s espacio', '%s espacios']))

// lleva pone la selección a la vista: el navegador no desplaza el cuadro al seleccionar desde el programa.
function lleva(ta, ini, fin, enfoca = true) {
  if (enfoca) ta.focus()
  ta.setSelectionRange(ini, fin)
  const alto = parseFloat(getComputedStyle(ta).lineHeight) || 20
  ta.scrollTop = Math.max(0, (posicion(ta.value, ini).linea - 1) * alto - ta.clientHeight / 3)
}

export const irALinea = (ta, n) => {
  const i = inicioDeLinea(ta.value, n)
  lleva(ta, i, i)
}

const el = (tag, clase, texto) => {
  const n = document.createElement(tag)
  if (clase) n.className = clase
  if (texto !== undefined) n.textContent = texto
  return n
}
const campo = (tipo, etiqueta, clase) => {
  const i = el('input', clase)
  i.type = tipo // sin name: ni se envía ni se guarda en la copia del navegador
  i.setAttribute('aria-label', etiqueta)
  if (tipo !== 'checkbox') i.placeholder = etiqueta
  return i
}
const boton = (texto, accion) => {
  const b = el('button', 'btn btn-pequeno', texto)
  b.type = 'button'
  b.addEventListener('click', accion)
  return b
}

const CLAVE_AJUSTE = 'jighub:editor:ajustar'
const CAMBIO_AJUSTE = 'ed:ajuste'

export const columnaDeNumeros = (texto) => {
  let n = 1
  for (let i = texto.indexOf('\n'); i >= 0; i = texto.indexOf('\n', i + 1)) n++
  return Array.from({ length: n }, (_, i) => i + 1).join('\n')
}

// montaNumeros pone los números de línea a la izquierda del cuadro. Con las líneas ajustadas no hay un número por renglón: se
// quitan. El cuadro no desplaza la columna solo, así que sigue su scroll.
export function montaNumeros(ta, signal) {
  const caja = el('div', 'ed-conlineas')
  const canal = el('pre', 'ed-numeros')
  canal.setAttribute('aria-hidden', 'true')
  ta.before(caja)
  caja.append(canal, ta)
  let pintados = null
  const sigue = () => (canal.scrollTop = ta.scrollTop)
  const pinta = () => {
    const estilo = getComputedStyle(ta)
    const hay = estilo.whiteSpace === 'pre'
    canal.hidden = !hay
    if (!hay) {
      ta.style.marginLeft = ta.style.width = ''
      return
    }
    const texto = columnaDeNumeros(ta.value)
    if (texto !== pintados) canal.textContent = (pintados = texto) + '\n\n' // dos de más: la barra horizontal del cuadro
    const ancho = `${String(texto.slice(texto.lastIndexOf('\n') + 1)).length + 2}ch`
    canal.style.width = ta.style.marginLeft = ancho
    ta.style.width = `calc(100% - ${ancho})`
    canal.style.font = estilo.font
    canal.style.lineHeight = estilo.lineHeight
    canal.style.paddingTop = `${parseFloat(estilo.paddingTop) + parseFloat(estilo.borderTopWidth)}px`
    sigue()
  }
  for (const nombre of ['input', 'focus', CAMBIO_AJUSTE]) ta.addEventListener(nombre, pinta, { signal })
  ta.addEventListener('scroll', sigue, { signal })
  // Cambió de tamaño o volvió a verse (las celdas y la vista previa lo esconden y lo rellenan por su cuenta).
  // En el siguiente cuadro: pintar cambia el ancho que se observa.
  const mira = typeof ResizeObserver === 'function' ? new ResizeObserver(() => requestAnimationFrame(pinta)) : null
  mira?.observe(ta)
  signal.addEventListener('abort', () => {
    mira?.disconnect()
    ta.style.marginLeft = ta.style.width = ''
    caja.replaceWith(ta)
  })
  pinta()
}
const recordado = () => {
  try {
    return localStorage.getItem(CLAVE_AJUSTE)
  } catch {
    return null
  }
}
const ajusta = (ta, si) => {
  ta.style.whiteSpace = si ? 'pre-wrap' : 'pre'
  ta.style.overflowWrap = si ? 'anywhere' : 'normal'
  ta.dispatchEvent(new Event(CAMBIO_AJUSTE))
}

// ajustesDeEscritura son los dos selectores de la barra: la sangría (solo para esta página) y el ajuste de líneas (se recuerda).
function ajustesDeEscritura(ta, alCambiar) {
  const sangria = el('select', 'entrada ed-sangria')
  sangria.setAttribute('aria-label', tx('Indentation', 'Sangría'))
  for (const [valor, texto] of [['', tx('Automatic indentation', 'Sangría automática')], ['2', tx('2 spaces', '2 espacios')], ['4', tx('4 spaces', '4 espacios')], ['8', tx('8 spaces', '8 espacios')], ['tab', tx('Tab', 'Tabulador')]]) {
    const o = el('option', '', texto)
    o.value = valor
    sangria.append(o)
  }
  sangria.addEventListener('change', () => {
    ta.dataset.sangria = sangria.value
    alCambiar()
  })
  const marca = campo('checkbox', tx('Wrap long lines', 'Ajustar líneas largas'))
  const antes = recordado()
  if (antes) ajusta(ta, antes === 'si')
  marca.checked = antes ? antes === 'si' : getComputedStyle(ta).whiteSpace === 'pre-wrap'
  marca.addEventListener('change', () => {
    ajusta(ta, marca.checked)
    try {
      localStorage.setItem(CLAVE_AJUSTE, marca.checked ? 'si' : 'no')
    } catch {}
  })
  const ajuste = el('label', 'ed-caso')
  ajuste.append(marca, tx(' Wrap lines', ' Ajustar líneas'))
  return [sangria, ajuste]
}

// montaBarra añade bajo el cuadro dónde está el cursor, «ir a la línea», la sangría, el ajuste de líneas y el panel de buscar
// (⌘/Ctrl+F dentro del cuadro). Devuelve la función que la repinta.
export function montaBarra(ta, ruta, signal) {
  const barra = el('div', 'ed-barra')
  const donde = el('span', 'ed-donde')
  const ir = campo('number', tx('Go to line', 'Ir a la línea'), 'entrada ed-ir')
  ir.min = '1'
  const panel = el('div', 'ed-buscar')
  panel.setAttribute('role', 'search')
  panel.hidden = true
  const aguja = campo('text', tx('Find', 'Buscar'), 'entrada mono')
  const nuevo = campo('text', tx('Replace with', 'Reemplazar por'), 'entrada mono')
  const mayus = campo('checkbox', tx('Match case', 'Distinguir mayúsculas'))
  const caso = el('label', 'ed-caso')
  caso.append(mayus, tx(' Match case', ' Distinguir mayúsculas'))
  const estado = el('span', 'ed-donde')
  estado.setAttribute('role', 'status')

  const situa = () => {
    const { linea, col } = posicion(ta.value, ta.selectionStart)
    const deProyecto = !ta.dataset.sangria && (ta.dataset.ecEstilo || ta.dataset.ecAncho) ? ' (.editorconfig)' : ''
    const sangria = nombreUnidad(unidadDeCuadro(ta, ruta()))
    donde.textContent = `${tx(`Line ${linea}, column ${col} · indentation: ${sangria}`, `Línea ${linea}, columna ${col} · sangría: ${sangria}`)}${deProyecto}`
  }
  const busca = (atras) => {
    const hay = coincidencias(ta.value, aguja.value, mayus.checked)
    if (!hay.length) {
      estado.textContent = aguja.value ? tx('Not found.', 'No aparece.') : ''
      return
    }
    let k = atras ? hay.findLastIndex((i) => i < ta.selectionStart) : hay.findIndex((i) => i >= ta.selectionEnd)
    if (k < 0) k = atras ? hay.length - 1 : 0
    lleva(ta, hay[k], hay[k] + aguja.value.length, false)
    const mas = hay.length === TOPE_COINCIDENCIAS ? tx(' or more', ' o más') : ''
    estado.textContent = `${tx(`${k + 1} of ${hay.length}`, `${k + 1} de ${hay.length}`)}${mas}`
    situa()
  }
  const abre = () => {
    panel.hidden = false
    const elegido = ta.value.slice(ta.selectionStart, ta.selectionEnd)
    if (elegido && !elegido.includes('\n')) aguja.value = elegido
    aguja.focus()
    aguja.select()
  }
  const cierra = () => {
    panel.hidden = true
    ta.focus()
  }
  const unaVez = () => {
    const elegido = ta.value.slice(ta.selectionStart, ta.selectionEnd)
    if (coincidencias(elegido, aguja.value, mayus.checked)[0] === 0 && elegido.length === aguja.value.length) {
      ta.focus()
      reemplaza(ta, nuevo.value)
    }
    busca(false)
  }
  const todas = () => {
    const r = reemplazaTodo(ta.value, aguja.value, nuevo.value, mayus.checked)
    if (r.n) {
      ta.focus()
      ta.select()
      reemplaza(ta, r.texto)
    }
    estado.textContent = txn(r.n, ['%s replacement.', '%s replacements.'], ['%s reemplazo.', '%s reemplazos.'])
    situa()
  }

  ir.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter') return
    e.preventDefault() // si no, el navegador envía el formulario
    if (e.isComposing || e.keyCode === 229) return
    irALinea(ta, Number(ir.value) || 1)
    situa()
  })
  panel.addEventListener('keydown', (e) => {
    const compone = e.isComposing || e.keyCode === 229
    if (e.key === 'Escape' && !compone) {
      e.preventDefault()
      cierra()
    } else if (e.key === 'Enter' && e.target.tagName === 'INPUT' && !e.ctrlKey && !e.metaKey) {
      e.preventDefault()
      if (!compone) busca(e.shiftKey)
    }
  })
  ta.addEventListener(
    'keydown',
    (e) => {
      if (e.key.toLowerCase() === 'f' && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey) {
        e.preventDefault()
        abre()
      }
    },
    { signal },
  )
  for (const nombre of ['keyup', 'click', 'input', 'focus']) ta.addEventListener(nombre, situa, { signal })

  barra.append(donde, ...ajustesDeEscritura(ta, situa), ir, boton(tx('Find and replace', 'Buscar y reemplazar'), () => (panel.hidden ? abre() : cierra())))
  panel.append(
    aguja,
    nuevo,
    caso,
    boton(tx('Previous', 'Anterior'), () => busca(true)),
    boton(tx('Next', 'Siguiente'), () => busca(false)),
    boton(tx('Replace', 'Reemplazar'), unaVez),
    boton(tx('Replace all', 'Reemplazar todo'), todas),
    boton(tx('Close', 'Cerrar'), cierra),
    estado,
  )
  ta.after(barra, panel)
  signal.addEventListener('abort', () => {
    barra.remove()
    panel.remove()
  })
  situa()
  return situa
}
