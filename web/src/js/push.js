// Web Push en el navegador (docs/diseno/telefono.md): lo que comparten Ajustes → Teléfono (telefono.js) y el reatado de
// cada página (reata.js). El service worker no se empaqueta y repite lo mínimo: internal/web/pwa/sw.js.

import { tx } from './idioma.js'

export const DUENO = 'jighub:push:cuenta' // localStorage: la cuenta que activó los avisos en este navegador
export const REATADO = 'jighub:push:reatado' // sessionStorage: ya se reató en esta pestaña
export const VISTO = 'jighub:push:en-lista' // sessionStorage: la huella de este dispositivo cuando salió en la lista

// tocaReatar dice si hay algo que hacer: atar de nuevo lo de la cuenta que activó los avisos aquí, o, ya sin sesión, olvidar
// lo apuntado. Va aparte de reata.js para que ese código solo se descargue entonces.
export const tocaReatar = (usuario, local, sesion) =>
  usuario ? local.getItem(DUENO) === usuario && sesion.getItem(REATADO) !== usuario : Boolean(sesion.getItem(REATADO) || sesion.getItem(VISTO))

export function aBytes(texto) {
  const b = atob(texto.replace(/-/g, '+').replace(/_/g, '/') + '='.repeat((4 - (texto.length % 4)) % 4))
  return Uint8Array.from(b, (c) => c.charCodeAt(0))
}

export const aTexto = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')

// El iPad se presenta como un Mac: se distingue porque tiene pantalla táctil.
export const esIOS = (nav) => /iPhone|iPad|iPod/.test(nav.userAgent) || (/Macintosh/.test(nav.userAgent) && nav.maxTouchPoints > 1)

export function nombre(nav) {
  const ua = nav.userAgent
  const sistema = esIOS(nav)
    ? /iPhone|iPod/.test(ua) ? 'iPhone' : 'iPad'
    : [['Android', /Android/], ['Mac', /Macintosh/], ['Windows', /Windows/], ['ChromeOS', /CrOS/], ['Linux', /Linux/]].find(([, r]) => r.test(ua))?.[0]
  // El orden importa: casi todos dicen también «Chrome» y «Safari».
  const navegador = [['Edge', /Edg(e|A|iOS)?\//], ['Opera', /OPR\//], ['Samsung Internet', /SamsungBrowser/], ['Firefox', /Firefox|FxiOS/], ['Chrome', /Chrome|CriOS/], ['Safari', /Safari/]].find(([, r]) => r.test(ua))?.[0]
  return [sistema, navegador].filter(Boolean).join(' · ') || tx('Browser', 'Navegador')
}

export const cuerpo = (sus, nav, tz) => ({
  endpoint: sus.endpoint,
  p256dh: aTexto(sus.getKey('p256dh')),
  auth: aTexto(sus.getKey('auth')),
  tz,
  nombre: nombre(nav),
})

// envia ata la suscripción a la sesión actual. Devuelve el estado HTTP (204 es que quedó) o 0 si no hubo respuesta. Sin
// sesión el servidor redirige a la entrada y llega un 200: tampoco cuenta.
// Con reatar (el automático) el servidor no crea nada: solo vuelve a atar un dispositivo que la cuenta ya tenga, por su
// dirección o por `anterior`; si no, responde 410.
export async function envia(sus, nav, pide = fetch, tz = Intl.DateTimeFormat().resolvedOptions().timeZone, reatar = false, anterior = undefined) {
  try {
    const r = await pide('/push/dispositivo', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ ...cuerpo(sus, nav, tz), ...(reatar && { reatar: true }), ...(anterior && { anterior }) }) })
    return r.status
  } catch {
    return 0
  }
}

// suscribe reutiliza la suscripción que haya si es de la misma clave; una de otra clave ya no sirve y se cambia.
export async function suscribe(gestor, clave) {
  const hay = await gestor.getSubscription()
  if (hay) {
    const suya = hay.options?.applicationServerKey
    if (!suya || aTexto(suya) === clave.replace(/=+$/, '')) return hay
    await hay.unsubscribe()
  }
  return gestor.subscribe({ userVisibleOnly: true, applicationServerKey: aBytes(clave) })
}

export async function huella(endpoint, subtle = crypto.subtle) {
  const h = await subtle.digest('SHA-256', new TextEncoder().encode(endpoint))
  return [...new Uint8Array(h)].map((b) => b.toString(16).padStart(2, '0')).join('')
}

// estado dice qué contar en Ajustes → Teléfono y si se ofrece el botón.
export function estado({ compatible, ios, instalado, permiso, enLista }) {
  if (!compatible) {
    if (ios && !instalado) return { boton: false, texto: tx('On iPhone and iPad notifications only arrive with jighub installed: in Safari, tap Share, then “Add to Home Screen”, and open jighub from that icon.', 'En iPhone y iPad los avisos solo llegan con jighub instalado: en Safari, toca Compartir, luego «Añadir a pantalla de inicio», y abre jighub desde ese icono.') }
    if (ios) return { boton: false, texto: tx('This device cannot receive notifications: it needs iOS or iPadOS 16.4 or later.', 'Este dispositivo no puede recibir avisos: hace falta iOS o iPadOS 16.4 o posterior.') }
    return { boton: false, texto: tx('This browser cannot receive notifications.', 'Este navegador no puede recibir avisos.') }
  }
  if (permiso === 'denied') return { boton: false, texto: tx('jighub notifications are blocked here. Allow them in the browser or phone settings and come back to this page.', 'Los avisos de jighub están bloqueados aquí. Permítelos en los ajustes del navegador o del teléfono y vuelve a esta página.') }
  if (permiso === 'granted' && enLista) return { boton: false, texto: tx('This device receives notifications.', 'Este dispositivo recibe avisos.') }
  return { boton: true, texto: tx('This device does not receive notifications.', 'Este dispositivo no recibe avisos.') }
}

export const porQueNo = (status) =>
  ({
    0: tx('The server did not respond. Check your connection and try again.', 'No hubo respuesta del servidor. Revisa tu conexión y reintenta.'),
    400: tx('jighub does not support this browser’s notification service.', 'jighub no admite el servicio de avisos de este navegador.'),
    404: tx('Notifications are turned off on this installation.', 'Los avisos están apagados en esta instalación.'),
    409: tx('You already have 10 devices with notifications. Remove one to turn on this one.', 'Ya tienes 10 dispositivos con avisos. Quita uno para activar este.'),
  })[status] || tx('Could not turn it on. Reload the page and try again.', 'No se pudo activar. Recarga la página y reintenta.')
