// Utilidades de la barra de un archivo: copiar la ruta, ajustar líneas largas y modo ancho. Es una isla sin Preact: el shell la descarga cuando la
// página trae la barra de un archivo (data-island="archivo"), así no pesa en el JS de todas las páginas. Los manejadores van en el
// documento (delegación) y se instalan una sola vez.

import { tx } from '../js/idioma.js'

const H = document.documentElement
const $$ = (s, r = document) => [...r.querySelectorAll(s)]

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
  // El texto de partida se guarda la primera vez: en otra pulsación seguida la etiqueta ya dice «Ruta copiada».
  const original = etiqueta ? (etiqueta.dataset.original ??= etiqueta.textContent) : ''
  clearTimeout(boton.vuelta)
  boton.dataset.hecho = '1' // en la barra compacta deja ver el texto mientras dura la confirmación
  try {
    await navigator.clipboard.writeText(boton.dataset.copiarRuta)
    aviso(tx('Path copied: ', 'Ruta copiada: ') + boton.dataset.copiarRuta)
    if (etiqueta) etiqueta.textContent = tx('Path copied', 'Ruta copiada')
  } catch {
    aviso(tx('Couldn’t copy the path', 'No se pudo copiar la ruta'))
    if (etiqueta) etiqueta.textContent = tx('Couldn’t copy', 'No se pudo copiar')
  }
  if (etiqueta)
    boton.vuelta = setTimeout(() => {
      etiqueta.textContent = original
      delete boton.dataset.hecho
    }, 1800)
}

// ---------- conmutadores que se recuerdan: ajustar líneas y modo ancho ----------
// Cada uno pone data-<attr>="si" en <html> (lo lee el CSS) y aria-pressed en su botón.
const CONMUTADORES = [
  { clave: 'jighub_ajuste_lineas', boton: 'data-ajuste-conmutar', attr: 'ajuste', nombre: () => tx('Line wrapping', 'Ajuste de líneas') },
  { clave: 'jighub_modo_ancho', boton: 'data-ancho-conmutar', attr: 'ancho', nombre: () => tx('Wide mode', 'Modo ancho') },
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
  aviso(c.nombre() + (guardado(c) ? tx(' on', ' activado') : tx(' off', ' desactivado')))
  // al cambiar el ancho o la altura de las filas, la línea elegida puede quedar fuera de la vista
  const sel = document.querySelector('.f.sel') || document.querySelector('.f:target')
  if (sel) sel.scrollIntoView({ block: 'center' })
}

const alClic = (e) => {
  const t = e.target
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
