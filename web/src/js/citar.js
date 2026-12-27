// «Citar en la respuesta» de un comentario o una descripción, también con «r»: lo seleccionado o, sin selección, el texto
// entero tal como se escribió (lo da …/comentarios/{id}/cita). La respuesta es la del hilo del comentario; la de una
// descripción, el cuadro de abajo.

import { tx } from './idioma.js'

const AMBITO = 'article.com, [data-citable]'

// Lo seleccionado dentro del texto de un solo comentario, ya como cita.
function elegido() {
  const s = getSelection()
  if (!s || s.isCollapsed || !s.rangeCount) return null
  const n = s.getRangeAt(0).commonAncestorContainer
  const el = n instanceof Element ? n : n.parentElement
  const texto = el?.closest('.prosa:not(.vista-previa)')
  const ambito = texto?.closest(AMBITO)
  const t = s.toString().replace(/^\n+|\s+$/g, '')
  if (!ambito || !t) return null
  const cuerpo = el.closest('pre') ? '```\n' + t + '\n```' : t
  return { ambito, cita: cuerpo.split('\n').map((l) => (l ? '> ' + l : '>')).join('\n') + '\n' }
}

function cuadro(ambito) {
  const d = ambito.closest('.hilo')?.querySelector('.hilo-pie details.editor')
  if (d) {
    d.open = true
    return d.querySelector('textarea[name=body]')
  }
  return document.querySelector('#nuevo-comentario, #nueva-respuesta')
}

function pon(ambito, cita) {
  const t = cuadro(ambito)
  if (!t) return window.jighub?.toast(tx('There is no box to reply in here.', 'Aquí no hay un cuadro donde responder.'), 'peligro')
  const antes = t.value.replace(/\s+$/, '')
  t.value = (antes ? antes + '\n\n' : '') + cita + '\n'
  t.dispatchEvent(new Event('input', { bubbles: true })) // el borrador y las sugerencias se enteran
  t.focus()
  t.setSelectionRange(t.value.length, t.value.length)
  t.scrollIntoView({ block: 'nearest' })
}

async function entero(url) {
  try {
    const r = await fetch(url, { credentials: 'same-origin' })
    // Sin sesión llega la página de entrar, con 200: solo vale el texto.
    if (r.ok && r.headers.get('content-type')?.startsWith('text/plain')) return await r.text()
  } catch {
    /* sin red: se avisa abajo */
  }
  window.jighub?.toast(tx('Couldn’t quote: reload the page.', 'No se pudo citar: recarga la página.'), 'peligro')
  return null
}

// Abrir el menú con el ratón deshace la selección: se guarda antes.
let guardada = null
document.addEventListener(
  'pointerdown',
  (e) => {
    if (e.target.closest?.('.com-menu > summary')) guardada = elegido()
  },
  true,
)

document.addEventListener('click', async (e) => {
  const b = e.target.closest?.('[data-citar]')
  if (!b) return
  const ambito = b.closest(AMBITO)
  const cita = [elegido(), guardada].find((x) => x?.ambito === ambito)?.cita ?? (await entero(b.dataset.citar))
  guardada = null
  b.closest('details').open = false
  if (cita) pon(ambito, cita)
})

document.addEventListener('keydown', (e) => {
  if (e.key !== 'r' || e.ctrlKey || e.metaKey || e.altKey || e.defaultPrevented) return
  if (e.target.closest?.('input,textarea,select,[contenteditable],dialog') || !window.jighub?.atajos?.()) return
  const s = elegido()
  if (!s || !s.ambito.querySelector('[data-citar]')) return
  e.preventDefault()
  pon(s.ambito, s.cita)
})
