// Atajos de Issues. En la lista ([data-issues]): j y k mueven la fila activa, x la marca, o o Enter la abre, c abre un issue nuevo,
// / lleva a la búsqueda, e cierra los marcados. En un issue ([data-issue]): c enfoca el comentario. «Marcar todos» marca la página.
// No actúan escribiendo en un campo ni con modificadores.
const hayCampo = (t) => t instanceof Element && t.closest('input, textarea, select, [contenteditable="true"], dialog[open]')

const filas = () => [...document.querySelectorAll('[data-issues] .iss-fila')]
const activa = () => filas().findIndex((f) => f.hasAttribute('data-activa'))

function fija(i) {
  const fs = filas()
  if (!fs.length) return
  const n = Math.max(0, Math.min(fs.length - 1, i))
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
document.querySelectorAll('.iss-lista').forEach(muestraValor)
document.addEventListener('htmx:afterSettle', () => document.querySelectorAll('.iss-lista').forEach(muestraValor))

document.addEventListener('keydown', (e) => {
  if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || hayCampo(e.target)) return
  if (window.jighub && window.jighub.atajos && !window.jighub.atajos()) return
  // Intro sobre un enlace o botón enfocado hace lo suyo: no abre la fila activa.
  if (e.key === 'Enter' && e.target instanceof Element && e.target.closest('a, button, summary')) return
  const lista = document.querySelector('[data-issues]')
  const issue = document.querySelector('[data-issue]')
  if (!lista && !issue) return
  if (issue && e.key === 'c') {
    const t = document.getElementById('nuevo-comentario')
    if (t) { e.preventDefault(); t.focus() }
    return
  }
  if (!lista) return
  const base = location.pathname.replace(/\/issues.*$/, '/issues')
  switch (e.key) {
    case 'j': e.preventDefault(); fija(activa() + 1); break
    case 'k': e.preventDefault(); fija(activa() < 0 ? 0 : activa() - 1); break
    case 'x': {
      const f = filas()[activa()]
      const c = f && f.querySelector('input[name=n]')
      if (c) { e.preventDefault(); c.checked = !c.checked }
      break
    }
    case 'o':
    case 'Enter': {
      const f = filas()[activa()]
      const a = f && f.querySelector('[data-fila-enlace]')
      if (a) { e.preventDefault(); a.click() }
      break
    }
    case 'c':
      if (lista.hasAttribute('data-global')) break // en /issues no hay proyecto donde abrir
      e.preventDefault(); location.assign(base + '/nuevo'); break
    case '/': {
      const q = document.querySelector('[data-iss-buscar]')
      if (q) { e.preventDefault(); q.focus(); q.select() }
      break
    }
    case 'e': {
      const marcados = document.querySelector('[data-issues] input[name=n]:checked')
      const form = document.querySelector('.iss-lista')
      if (marcados && form) {
        e.preventDefault()
        form.querySelector('[name=accion]').value = 'cerrar'
        form.requestSubmit()
      }
      break
    }
  }
})

document.addEventListener('change', (e) => {
  const t = e.target
  if (!(t instanceof HTMLInputElement) && !(t instanceof HTMLSelectElement)) return
  if (t.matches('[data-iss-todos]')) {
    document.querySelectorAll('[data-issues] input[name=n]').forEach((c) => (c.checked = t.checked))
  } else if (t.matches('select[name=accion]')) {
    muestraValor(t.form)
  } else if (t.matches('[data-iss-auto]')) {
    t.form && t.form.requestSubmit()
  }
})
