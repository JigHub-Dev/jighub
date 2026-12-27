// «¿Por qué esto es así?»: el panel de fuentes junto al código. Es una isla: se carga al abrirlo y se monta en cada panel.
const $ = (s) => document.querySelector(s)
const cierra = () => {
  const hueco = document.getElementById('porque')
  if (!hueco?.firstElementChild) return false
  hueco.replaceChildren()
  $('[data-porque-abrir]')?.focus({ preventScroll: true })
  return true
}
const estrecha = () => matchMedia('(max-width: 700px)').matches
// En el teléfono, la hoja de quién escribió la línea (codigo.js) iría encima del panel, que ya lo dice.
const sinHoja = () => $('[data-porque-panel]') && $('.autoria-linea')?.remove()
const enfoca = () => {
  sinHoja()
  $('#porque-t')?.focus({ preventScroll: true })
  // Después de codigo.js, que al asentar htmx vuelve a centrar las líneas: en pantalla estrecha quedarían bajo la hoja.
  if (estrecha()) setTimeout(() => $('.f.sel')?.scrollIntoView({ block: 'start' }), 80)
}
// Lo escrito en el campo y la función elegida no se pisan entre sí.
document.addEventListener('input', (e) => {
  const t = e.target
  if (t.matches?.('[data-porque-campo]') && $('[data-porque-simbolo]')) $('[data-porque-simbolo]').value = ''
  if (t.matches?.('[data-porque-simbolo]') && t.value && $('[data-porque-campo]')) $('[data-porque-campo]').value = ''
})
document.addEventListener('click', (e) => {
  if (e.target.closest?.('[data-porque-cerrar]')) return cierra()
  // En pantallas estrechas el panel tapa la parte de abajo: la línea a la que se salta queda por encima.
  const salto = e.target.closest?.('[data-porque-linea]')
  if (!salto) return
  const id = (salto.hash || '').slice(1).split('-')[0]
  const fila = window.jighub?.filaDe?.(+id.slice(1)) || document.getElementById(id)
  const panel = $('[data-porque-panel]')
  if (fila && panel) fila.style.scrollMarginBottom = estrecha() ? `${panel.offsetHeight}px` : ''
})
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Escape' || e.defaultPrevented || e.target.closest?.('dialog')) return
  if (cierra()) e.preventDefault()
})

// Las líneas elegidas son las de la dirección (#L10 o #L10-L20); codigo.js la cambia al elegir y no sabe nada del panel.
const elegidas = () => {
  const m = /^#L(\d+)(?:-L?(\d+))?$/.exec(location.hash)
  if (!m) return ''
  return [...new Set(m.slice(1).filter(Boolean).map(Number).sort((a, b) => a - b))].join('-')
}
const pon = (v) => {
  const campo = $('[data-porque-campo]')
  if (!campo || !v) return null
  campo.value = v
  const simbolo = $('[data-porque-simbolo]')
  if (simbolo) simbolo.value = ''
  return campo
}
document.addEventListener('htmx:configRequest', (e) => {
  if (e.detail.elt?.matches?.('[data-porque-abrir]') && elegidas()) e.detail.parameters.lineas = elegidas()
})
// Con el panel abierto, el campo sigue a las líneas que se eligen en el código.
document.addEventListener('click', (e) => {
  if (!e.target.closest?.('.vista-codigo')) return
  pon(elegidas())
  sinHoja()
})

// La primera vez el panel se pidió antes de que este guion existiera, sin las líneas: se piden ahora.
let primero = true
export const montar = () => {
  if (primero && !$('[data-porque-simbolo]')?.value && !$('[data-porque-campo]')?.value) {
    const form = pon(elegidas())?.form
    if (form) {
      // La isla puede montarse antes de que htmx atienda el panel recién puesto: sin esto, el envío lo haría el navegador,
      // cargando otra página sin el panel.
      window.htmx?.process(form)
      form.requestSubmit()
    }
  }
  primero = false
  enfoca()
}
export const desmontar = () => {}
