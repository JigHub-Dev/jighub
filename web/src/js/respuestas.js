// Respuestas guardadas en el cuadro de comentario. El selector ([data-resp], un <details>) pide su lista al abrirse; elegir una
// inserta su texto donde está el cursor del cuadro de su formulario. Ctrl + . abre el selector (también desde dentro del cuadro),
// ↑ y ↓ mueven entre las respuestas y Escape lo cierra y devuelve el foco al cuadro.
const cuadroDe = (d) => {
  const f = d.closest('form')
  return f && f.querySelector('textarea[name=body]')
}

const pide = (d) => window.htmx?.ajax('GET', d.dataset.respUrl, { target: d.querySelector('.resp-panel'), swap: 'innerHTML' })

// toggle no sube por el árbol: se escucha en captura.
document.addEventListener(
  'toggle',
  (e) => {
    const d = e.target
    if (d instanceof HTMLDetailsElement && d.hasAttribute('data-resp') && d.open) pide(d)
  },
  true,
)
// El módulo llega al acercarse al cuadro: si el selector se abrió antes, su lista se pide ahora.
document.querySelectorAll('details[data-resp][open]').forEach(pide)

function abre(d) {
  const foco = () => {
    const b = d.querySelector('.resp-item')
    if (b) b.focus()
    else d.querySelector('summary').focus()
  }
  if (d.open) return foco()
  // Al abrirse pide la lista de nuevo: el foco va al primer elemento cuando llega.
  d.addEventListener('htmx:afterSwap', foco, { once: true })
  d.open = true
}

document.addEventListener('keydown', (e) => {
  if (e.key === '.' && (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && !e.defaultPrevented) {
    const dentro = e.target instanceof Element ? e.target.closest('form') : null
    const d = (dentro && dentro.querySelector('[data-resp]')) || document.querySelector('[data-resp]')
    if (d) {
      e.preventDefault()
      abre(d)
    }
    return
  }
  const d = e.target instanceof Element ? e.target.closest('[data-resp]') : null
  if (!d || e.ctrlKey || e.metaKey || e.altKey) return
  if (e.key === 'Escape' && d.open) {
    e.preventDefault()
    d.open = false
    const t = cuadroDe(d)
    if (t) t.focus()
  } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && d.open) {
    const items = [...d.querySelectorAll('.resp-item')]
    if (!items.length) return
    e.preventDefault()
    const i = items.indexOf(document.activeElement)
    const n = e.key === 'ArrowDown' ? i + 1 : i - 1
    items[(n + items.length) % items.length].focus()
  }
})

document.addEventListener('click', (e) => {
  const b = e.target instanceof Element ? e.target.closest('.resp-item') : null
  if (!b) return
  const d = b.closest('[data-resp]')
  const t = d && cuadroDe(d)
  if (!t) return
  e.preventDefault()
  const ini = t.selectionStart ?? t.value.length
  const fin = t.selectionEnd ?? ini
  t.setRangeText(b.dataset.respTexto || '', ini, fin, 'end')
  t.dispatchEvent(new Event('input', { bubbles: true }))
  d.open = false
  t.focus()
})
