// Enlaces a líneas que enseñan el código (docs/diseno/CITAS-DE-CODIGO.md). Bajo un enlace permanente escrito suelto en un texto
// (/org/proyecto/archivo/@N/ruta#L3-L9 de este jighub) se pide ese trozo con la sesión de quien mira y se pinta. Si no se puede
// (sin acceso, no existe, binario, demasiado grande) queda el enlace. shell.js descarga este guion solo donde hay alguno.

const RUTA = /^\/([^/]+)\/([^/]+)\/archivo\/([^/]*@\d+)\/(.+)$/
const TRAMO = /^#L([1-9]\d{0,6})(?:-L?([1-9]\d{0,6}))?$/
const MAXIMO = 6 // trozos por página: cada uno es una petición

// cita devuelve la dirección del trozo de un enlace, o null si no es un enlace permanente a líneas de este sitio.
export const cita = (href, origen) => {
  let u
  try {
    u = new URL(href)
  } catch {
    return null
  }
  if (u.origin !== origen || u.search) return null
  const r = RUTA.exec(u.pathname)
  const l = TRAMO.exec(u.hash)
  if (!r || !l) return null
  return `/${r[1]}/${r[2]}/lineas/${r[3]}/${r[4]}?l=${l[1]}${l[2] ? '-' + l[2] : ''}`
}

// suelto: el texto del enlace es la propia dirección, no unas palabras con enlace.
const suelto = (a) => {
  const t = a.textContent.trim()
  if (!/^https?:\/\//.test(t)) return false
  try {
    return new URL(t).href === a.href
  } catch {
    return false
  }
}

// Nada se guarda: cada vez que se pinta el texto se pide de nuevo, con los permisos de ahora.
const pide = (url) =>
  fetch(url, { credentials: 'same-origin', redirect: 'error', cache: 'no-store' }).then((r) => (r.ok ? r.text() : ''), () => '')

const coloca = (a, html) => {
  const t = document.createElement('template')
  t.innerHTML = html
  const caja = t.content.querySelector('.cita-codigo')
  if (!caja || !a.isConnected) return
  const p = a.closest('p')
  if (p) p.after(caja)
  else (a.closest('li, td, dd') || a.parentElement).append(caja)
}

export const pinta = () => {
  let quedan = MAXIMO - document.querySelectorAll('a[data-cita="si"]').length
  for (const a of document.querySelectorAll('.prosa a[href*="/archivo/"][href*="#L"]:not([data-cita])')) {
    a.dataset.cita = 'no'
    if (quedan <= 0 || !suelto(a)) continue
    const url = cita(a.href, location.origin)
    if (!url) continue
    a.dataset.cita = 'si'
    quedan--
    pide(url).then((html) => html && coloca(a, html))
  }
}

// Un observador cubre lo que llega después (htmx, la conversación en directo, la vista previa del editor).
if (typeof document !== 'undefined') {
  let pendiente = false
  new MutationObserver(() => {
    if (pendiente) return
    pendiente = true
    requestAnimationFrame(() => {
      pendiente = false
      pinta()
    })
  }).observe(document.documentElement, { childList: true, subtree: true })
  pinta()
}
