// Atajos de Issues. En la lista ([data-issues]): j y k mueven la fila activa, x la marca, o o Enter la abre, c abre un issue nuevo,
// / lleva a la búsqueda, e cierra los marcados; l, a y m preparan etiqueta, asignado o hito para los marcados y, sin marcados,
// abren ese filtro. En un issue ([data-issue]): c enfoca el comentario, l, a y m van a sus cajas, n abre otro issue, u vuelve a la
// lista y / busca (la paleta). Todos pulsan o enfocan algo que la página pinta: sin el control (por permisos) no hacen nada.
// No actúan escribiendo en un campo, con modificadores ni con los atajos de una sola tecla apagados.
const hayCampo = (t) => t?.isContentEditable || t?.closest?.('input, textarea, select, [contenteditable="true"], dialog[open]')

const filas = (doc) => [...doc.querySelectorAll('[data-issues] .iss-fila')]
// La fila activa es la que tiene el foco (se pudo llegar con Tab); si no, la última elegida con j y k.
const activa = (doc, fs) => {
  const i = fs.indexOf(doc.activeElement?.closest?.('.iss-fila'))
  return i >= 0 ? i : fs.findIndex((f) => f.hasAttribute('data-activa'))
}

function fija(doc, paso) {
  const fs = filas(doc)
  if (!fs.length) return
  const i = activa(doc, fs)
  const n = i < 0 ? 0 : Math.max(0, Math.min(fs.length - 1, i + paso))
  fs.forEach((f, j) => (j === n ? f.setAttribute('data-activa', '') : f.removeAttribute('data-activa')))
  fs[n].scrollIntoView({ block: 'nearest' })
  // El foco va con la fila: si no, el lector (y la lupa) no se enteran.
  fs[n].querySelector('[data-fila-enlace]')?.focus({ preventScroll: true })
}

// La barra de lote enseña solo el selector (o el campo de número) que la acción elegida necesita.
function muestraValor(form) {
  if (!form) return
  const a = form.querySelector('select[name=accion]')
  if (!a) return
  form.querySelectorAll('[data-lote]').forEach((s) => {
    const si = s.dataset.lote.split(' ').includes(a.value)
    s.hidden = !si
    s.disabled = !si
  })
}

const pulsa = (e, el) => el && (e.preventDefault(), el.click())

function enIssue(e, doc, issue) {
  if (e.key === 'c') {
    const t = doc.getElementById('nuevo-comentario')
    if (t) { e.preventDefault(); t.focus() }
    return
  }
  if (e.key === 'n') return pulsa(e, issue.querySelector('.pagina-acciones a[href$="/issues/nuevo"]'))
  if (e.key === 'u') return pulsa(e, issue.querySelector('.pagina-acciones a[href$="/issues"]'))
  if (e.key === '/') return pulsa(e, doc.querySelector('[data-paleta]'))
  // Como en GitHub: `l` etiquetas, `a` asignados, `m` hito. El foco va al control para añadir o elegir, nunca a un «Quitar».
  const caja = { l: 'etiquetas', a: 'asignados', m: 'hito' }[e.key]
  const c = caja && doc.getElementById(caja)
  if (!c) return
  e.preventDefault()
  const t = c.querySelector('select, input:not([type=hidden]), summary')
  c.scrollIntoView({ block: 'nearest' })
  if (t) return t.focus({ preventScroll: true })
  c.tabIndex = -1 // sin permiso no hay controles: al menos se va a la caja
  c.focus({ preventScroll: true })
}

// l, a y m en la lista: la acción de la barra de lote y la columna del menú «Filtros».
const DE_LISTA = { l: ['etiquetar', 'etiqueta'], a: ['asignar', 'asignado'], m: ['hito', 'hito'] }

function loteOFiltro(e, lista, [accion, filtro]) {
  if (lista.querySelector('input[name=n]:checked')) {
    // Solo deja la acción elegida y el foco en su valor: aplicar sigue siendo cosa de la persona.
    const form = lista.querySelector('.iss-lista')
    const sel = form?.querySelector('select[name=accion]')
    if (!sel) return
    e.preventDefault()
    sel.value = accion
    muestraValor(form)
    form.querySelector(`[data-lote~="${accion}"]`)?.focus()
    return
  }
  const columna = lista.querySelector(`[data-filtro="${filtro}"]`)
  const menu = columna?.closest('details')
  if (!menu) return
  e.preventDefault()
  menu.open = true
  ;(columna.querySelector('a') || menu.querySelector('summary'))?.focus()
}

function enLista(e, doc, lista) {
  if (DE_LISTA[e.key]) return loteOFiltro(e, lista, DE_LISTA[e.key])
  switch (e.key) {
    case 'j': e.preventDefault(); fija(doc, 1); break
    case 'k': e.preventDefault(); fija(doc, -1); break
    case 'x':
    case 'o':
    case 'Enter': {
      const fs = filas(doc)
      const f = fs[activa(doc, fs)]
      if (e.key === 'x') {
        const c = f?.querySelector('input[name=n]')
        if (c) { e.preventDefault(); c.checked = !c.checked }
      } else pulsa(e, f?.querySelector('[data-fila-enlace]'))
      break
    }
    // El enlace «Nuevo issue» de la página: no está sin permiso ni en /issues, donde no hay proyecto en el que abrir.
    case 'c': pulsa(e, lista.querySelector('a[href$="/issues/nuevo"]')); break
    case '/': {
      const q = lista.querySelector('[data-iss-buscar]')
      if (q) { e.preventDefault(); q.focus(); q.select() }
      break
    }
    case 'e': {
      const form = lista.querySelector('.iss-lista')
      if (form && lista.querySelector('input[name=n]:checked')) {
        e.preventDefault()
        form.querySelector('[name=accion]').value = 'cerrar'
        form.requestSubmit()
      }
      break
    }
  }
}

export function atiende(e, doc, encendidos) {
  if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || e.isComposing || hayCampo(e.target) || !encendidos()) return
  if (e.repeat && e.key !== 'j' && e.key !== 'k') return // una tecla pegada no manda el lote dos veces
  // Intro sobre un enlace o botón enfocado hace lo suyo: no abre la fila activa.
  if (e.key === 'Enter' && e.target?.closest?.('a, button, summary')) return
  const issue = doc.querySelector('[data-issue]')
  if (issue) return enIssue(e, doc, issue)
  const lista = doc.querySelector('[data-issues]')
  if (lista) enLista(e, doc, lista)
}

function cambiado(e) {
  const t = e.target
  if (!(t instanceof HTMLInputElement) && !(t instanceof HTMLSelectElement)) return
  if (t.matches('[data-iss-todos]')) {
    document.querySelectorAll('[data-issues] input[name=n]').forEach((c) => (c.checked = t.checked))
  } else if (t.matches('select[name=accion]')) {
    muestraValor(t.form)
  } else if (t.matches('[data-iss-auto]')) {
    t.form?.requestSubmit()
  }
}

if (typeof document !== 'undefined') {
  const lotes = () => document.querySelectorAll('.iss-lista').forEach(muestraValor)
  lotes()
  document.addEventListener('htmx:afterSettle', lotes)
  document.addEventListener('keydown', (e) => atiende(e, document, () => window.jighub?.atajos?.() !== false))
  document.addEventListener('change', cambiado)
}
