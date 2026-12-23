// Escribir markdown en un cuadro de texto como en GitHub: ⌘ (o Ctrl) + B, I, E y K, pegar una dirección sobre lo
// seleccionado la enlaza e Intro continúa listas, tareas y citas. Lo carga shell.js al entrar en un cuadro de texto.

const CAMPOS = 'textarea[name="body"], textarea[data-enviar-con-cmd], textarea#d-texto, textarea#p-desc, textarea#lote-resumen, [data-island="diff"] textarea'
const DIRECCION = /^https?:\/\/[^\s<>]+$/
// Sangría y «>» de una cita, y detrás el marcador de una lista, con su casilla si la lleva.
const ELEMENTO = /^([ \t]*(?:>[ \t]?)*[ \t]*)((?:[-*+]|\d{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+)?)?/

const esCampo = (t) => t instanceof HTMLTextAreaElement && !t.readOnly && t.matches(CAMPOS)

// Dentro de un bloque con vallas o de `código` nada de esto aplica.
export function enCodigo(texto, pos) {
  const antes = texto.slice(0, pos)
  if ((antes.match(/^[ \t>]*(```|~~~)/gm) || []).length % 2) return true
  return (antes.slice(antes.lastIndexOf('\n') + 1).split('`').length - 1) % 2 === 1
}

// envuelve pone o quita la marca alrededor de [a, b): devuelve qué tramo cambiar, por qué y qué dejar seleccionado.
export function envuelve(texto, a, b, marca) {
  while (a < b && /\s/.test(texto[a])) a++
  while (b > a && /\s/.test(texto[b - 1])) b--
  const n = marca.length
  if (texto.slice(Math.max(0, a - n), a) === marca && texto.slice(b, b + n) === marca) {
    return [a - n, b + n, texto.slice(a, b), a - n, b - n]
  }
  if (b - a >= 2 * n && texto.startsWith(marca, a) && texto.slice(b - n, b) === marca) {
    return [a, b, texto.slice(a + n, b - n), a, b - 2 * n]
  }
  return [a, b, marca + texto.slice(a, b) + marca, a + n, b + n]
}

// intro es lo que hace Intro con el cursor en pos, o null si es el salto de línea de siempre.
export function intro(texto, pos) {
  const inicio = texto.lastIndexOf('\n', pos - 1) + 1
  let fin = texto.indexOf('\n', pos)
  if (fin < 0) fin = texto.length
  const [todo, sangria, marcador = ''] = texto.slice(inicio, fin).match(ELEMENTO)
  if ((!marcador && !sangria.includes('>')) || pos - inicio < todo.length || enCodigo(texto, inicio)) return null
  // Un elemento vacío cierra la lista (o la cita).
  if (!texto.slice(inicio + todo.length, fin).trim()) {
    const queda = marcador ? sangria : ''
    return [inicio, fin, queda, inicio + queda.length, inicio + queda.length]
  }
  const sigue = marcador.replace(/^\d+/, (n) => String(Number(n) + 1)).replace(/\[[xX]\]/, '[ ]')
  const nuevo = '\n' + sangria + sigue
  return [pos, pos, nuevo, pos + nuevo.length, pos + nuevo.length]
}

// insertText conserva el «deshacer» del navegador; donde no lo hay, se cambia el valor.
function cambia(t, [desde, hasta, texto, selDesde, selHasta]) {
  t.focus()
  t.setSelectionRange(desde, hasta)
  if (!document.execCommand(texto ? 'insertText' : 'delete', false, texto)) {
    t.setRangeText(texto, desde, hasta, 'end')
    t.dispatchEvent(new Event('input', { bubbles: true }))
  }
  t.setSelectionRange(selDesde, selHasta)
}

function enlace(texto, a, b) {
  const sel = texto.slice(a, b)
  if (DIRECCION.test(sel)) return [a, b, `[](${sel})`, a + 1, a + 1]
  const d = a + sel.length + 3
  return [a, b, `[${sel}](url)`, d, d + 3]
}

function codigo(texto, a, b) {
  if (!texto.slice(a, b).includes('\n')) return envuelve(texto, a, b, '`')
  const bloque = '```\n' + texto.slice(a, b).replace(/\n+$/, '') + '\n```'
  const salto = a === 0 || texto[a - 1] === '\n' ? '' : '\n'
  return [a, b, salto + bloque, a + salto.length + 4, a + salto.length + bloque.length - 4]
}

function arranca() {
  const mac = /Mac|iPhone|iPad/.test(navigator.platform)

  // En captura: ⌘K sobre una selección es un enlace, no la paleta.
  document.addEventListener(
    'keydown',
    (e) => {
      const t = e.target
      const mod = mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey
      if (!mod || e.altKey || e.shiftKey || e.defaultPrevented || !esCampo(t)) return
      const tecla = e.key.toLowerCase()
      const [a, b] = [t.selectionStart, t.selectionEnd]
      let paso = null
      if (tecla === 'b') paso = envuelve(t.value, a, b, '**')
      else if (tecla === 'i') paso = envuelve(t.value, a, b, '_')
      else if (tecla === 'e') paso = codigo(t.value, a, b)
      else if (tecla === 'k' && a !== b) paso = enlace(t.value, a, b)
      if (!paso) return
      e.preventDefault()
      e.stopPropagation()
      cambia(t, paso)
    },
    true,
  )

  // Sin captura: con la lista de @ y # abierta, Intro elige de ella y no llega aquí.
  document.addEventListener('keydown', (e) => {
    const t = e.target
    if (e.key !== 'Enter' || e.shiftKey || e.ctrlKey || e.metaKey || e.altKey || e.isComposing || e.keyCode === 229 || e.defaultPrevented) return
    if (!esCampo(t) || t.selectionStart !== t.selectionEnd) return
    const paso = intro(t.value, t.selectionStart)
    if (!paso) return
    e.preventDefault()
    cambia(t, paso)
  })

  document.addEventListener('paste', (e) => {
    const t = e.target
    if (e.defaultPrevented || !esCampo(t) || e.clipboardData?.files.length) return
    const url = e.clipboardData?.getData('text/plain').trim() ?? ''
    const [a, b] = [t.selectionStart, t.selectionEnd]
    const sel = t.value.slice(a, b)
    if (a === b || !DIRECCION.test(url) || DIRECCION.test(sel.trim()) || sel.includes('\n')) return
    if (t.value.slice(0, a).endsWith('](') || enCodigo(t.value, a)) return
    e.preventDefault()
    const texto = `[${sel.replace(/[[\]]/g, '\\$&')}](${url.replace(/\)/g, '%29')})`
    cambia(t, [a, b, texto, a + texto.length, a + texto.length])
  })
}

if (typeof document !== 'undefined') arranca()
