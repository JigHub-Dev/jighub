// Búsqueda de texto: «/» enfoca el buscador (en la página de búsqueda) y deja el cursor al final.
const enCampo = (t) => t && t.closest && t.closest('input,textarea,select,[contenteditable],dialog')

document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.key !== '/' || e.metaKey || e.ctrlKey || e.altKey || enCampo(e.target)) return
  if (window.jighub?.atajos && !window.jighub.atajos()) return
  const campo = document.querySelector('[data-busqueda] input[name="q"]')
  if (!campo) return
  e.preventDefault()
  campo.focus()
  campo.select()
})
