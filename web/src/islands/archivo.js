// Utilidades de la barra de un archivo: copiar la ruta, ajustar líneas largas y modo ancho. Es una isla sin Preact: el shell la descarga cuando la
// página trae la barra de un archivo (data-island="archivo"), así no pesa en el JS de todas las páginas. Los manejadores van en el
// documento (delegación) y se instalan una sola vez.

const H = document.documentElement
const $$ = (s, r = document) => [...r.querySelectorAll(s)]

// ---------- copiar contenido ----------
// El archivo se pide a /crudo al pulsar. ClipboardItem recibe la promesa: Safari solo deja copiar si se llama dentro del clic.
const copiaContenido = (boton) => {
  const texto = fetch(boton.dataset.copiarContenido, { credentials: 'same-origin' }).then(async (r) => {
    if (!r.ok) throw new Error(String(r.status))
    return new Blob([await r.arrayBuffer()], { type: 'text/plain' })
  })
  const copiado =
    window.ClipboardItem && navigator.clipboard?.write
      ? navigator.clipboard.write([new ClipboardItem({ 'text/plain': texto })])
      : texto.then((b) => b.text()).then((t) => navigator.clipboard.writeText(t))
  copiado.then(
    () => (aviso('Contenido copiado'), window.jighub?.toast?.('Contenido copiado', 'ok')),
    () => (aviso('No se pudo copiar el contenido'), window.jighub?.toast?.('No se pudo copiar el contenido', 'error')),
  )
}

// ---------- copiar ruta ----------
const aviso = (texto) => {
  for (const r of $$('[data-archivo-aviso]')) {
    r.textContent = ''
    // un cambio de texto en una región aria-live se anuncia; vaciarla antes hace que se repita si se copia dos veces
    setTimeout(() => (r.textContent = texto), 30)
  }
}
const copiaRuta = async (boton) => {
  const etiqueta = boton.querySelector('span')
  const original = etiqueta ? etiqueta.textContent : ''
  boton.dataset.hecho = '1' // en la barra compacta deja ver el texto mientras dura la confirmación
  try {
    await navigator.clipboard.writeText(boton.dataset.copiarRuta)
    aviso('Ruta copiada: ' + boton.dataset.copiarRuta)
    if (etiqueta) etiqueta.textContent = 'Ruta copiada'
  } catch {
    aviso('No se pudo copiar la ruta')
    if (etiqueta) etiqueta.textContent = 'No se pudo copiar'
  }
  if (etiqueta)
    setTimeout(() => {
      etiqueta.textContent = original
      delete boton.dataset.hecho
    }, 1800)
}

// ---------- conmutadores que se recuerdan: ajustar líneas y modo ancho ----------
// Cada uno pone data-<attr>="si" en <html> (lo lee el CSS) y aria-pressed en su botón.
const CONMUTADORES = [
  { clave: 'jighub_ajuste_lineas', boton: 'data-ajuste-conmutar', attr: 'ajuste', nombre: 'Ajuste de líneas' },
  { clave: 'jighub_modo_ancho', boton: 'data-ancho-conmutar', attr: 'ancho', nombre: 'Modo ancho' },
]
const guardado = (c) => {
  try {
    return localStorage.getItem(c.clave) === '1'
  } catch {
    return false
  }
}
const pinta = () => {
  for (const c of CONMUTADORES) {
    const on = guardado(c)
    if (on) H.dataset[c.attr] = 'si'
    else delete H.dataset[c.attr]
    for (const b of $$('[' + c.boton + ']')) b.setAttribute('aria-pressed', String(on))
  }
}
const conmuta = (c) => {
  try {
    localStorage.setItem(c.clave, guardado(c) ? '0' : '1')
  } catch {}
  pinta()
  aviso(c.nombre + (guardado(c) ? ' activado' : ' desactivado'))
  // al cambiar el ancho o la altura de las filas, la línea elegida puede quedar fuera de la vista
  const sel = document.querySelector('.f.sel') || document.querySelector('.f:target')
  if (sel) sel.scrollIntoView({ block: 'center' })
}

const alClic = (e) => {
  const t = e.target
  const cc = t.closest && t.closest('[data-copiar-contenido]')
  if (cc) return copiaContenido(cc)
  const cr = t.closest && t.closest('[data-copiar-ruta]')
  if (cr) return copiaRuta(cr)
  const c = t.closest && CONMUTADORES.find((c) => t.closest('[' + c.boton + ']'))
  if (c) conmuta(c)
}

let instalado = false
export function montar() {
  if (!instalado) {
    instalado = true
    document.addEventListener('click', alClic)
    document.addEventListener('htmx:afterSettle', pinta)
  }
  pinta()
}
export function desmontar() {}
