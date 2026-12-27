// Service worker de jighub: solo avisos (docs/diseno/telefono.md). No guarda ninguna página ni intercepta peticiones; no tiene
// oyente «fetch» a propósito. Se sirve tal cual, sin empaquetar: lo que repite de web/src/js/push.js es lo mínimo.
'use strict'

const ICONO = '/pwa/icono-192.png'

// destino solo admite direcciones de este origen; cualquier otra cosa lleva al inicio.
function destino(u) {
  const inicio = new URL('/', self.location.origin)
  try {
    const url = new URL(u || '/', inicio)
    if (url.origin === inicio.origin) return url.href
  } catch {
    /* no es una dirección */
  }
  return inicio.href
}

// Todo push enseña un aviso, aunque la carga no se entienda: callar hace que el navegador retire la suscripción.
function muestra(datos) {
  let c = {}
  try {
    c = datos.json() || {}
  } catch {
    /* sin carga o no es JSON */
  }
  // aquí no hay página de la que tomar el idioma: el del navegador
  const nuevo = self.navigator.language?.startsWith('es') ? 'Hay algo nuevo.' : 'There’s something new.' // idioma: no (van los dos)
  const opciones = { body: c.b || nuevo, icon: ICONO, data: { u: destino(c.u) } }
  // con «tag» el aviso sustituye al anterior de su grupo, y vuelve a sonar
  if (c.tag) Object.assign(opciones, { tag: String(c.tag), renotify: true })
  return self.registration.showNotification(c.t || 'jighub', opciones)
}

// sinMarca quita «de_aviso», lo que llevan los enlaces de avisos: la misma página con ella o sin ella es la misma ventana.
function sinMarca(u) {
  const url = new URL(u)
  url.searchParams.delete('de_aviso')
  return url.href
}

async function abre(u) {
  const url = destino(u)
  const ventanas = (await self.clients.matchAll({ type: 'window', includeUncontrolled: true })).filter((v) => v.frameType !== 'nested')
  const misma = ventanas.find((v) => sinMarca(v.url) === sinMarca(url))
  if (misma) return misma.focus()
  const ventana = ventanas.find((v) => v.focused) || ventanas[0]
  if (ventana) {
    try {
      // navegar antes de enfocar: si falla, el toque sigue sirviendo para abrir otra
      const w = await ventana.navigate(url)
      return await (w || ventana).focus()
    } catch {
      /* esta ventana no se deja llevar */
    }
  }
  return self.clients.openWindow(url)
}

const texto = (buf) => btoa(String.fromCharCode(...new Uint8Array(buf))).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')

async function resuscribe(e) {
  const vieja = e.oldSubscription
  let sus = e.newSubscription
  if (!vieja) {
    // Sin saber a cuál sustituye no se apunta nada: lo automático no crea dispositivos.
    await (sus || (await self.registration.pushManager.getSubscription()))?.unsubscribe()
    return
  }
  if (!sus) {
    let clave = vieja.options?.applicationServerKey
    if (!clave) {
      const r = await fetch('/push/clave', { credentials: 'same-origin' })
      if (!r.ok) return
      const b = atob((await r.json()).clave.replace(/-/g, '+').replace(/_/g, '/'))
      clave = Uint8Array.from(b, (c) => c.charCodeAt(0))
    }
    sus = await self.registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: clave })
  }
  const ua = self.navigator.userAgent
  const sistema = ['iPhone', 'iPad', 'Android', 'Macintosh', 'Windows', 'Linux'].find((s) => ua.includes(s))
  // Es automático: el servidor solo sigue a un dispositivo de la cuenta con sesión aquí; si no lo tiene, 410 y se suelta.
  const r = await fetch('/push/dispositivo', {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      endpoint: sus.endpoint,
      p256dh: texto(sus.getKey('p256dh')),
      auth: texto(sus.getKey('auth')),
      tz: Intl.DateTimeFormat().resolvedOptions().timeZone,
      nombre: sistema === 'Macintosh' ? 'Mac' : sistema || 'Navegador', // idioma: no (se guarda con el dispositivo)
      reatar: true,
      anterior: vieja.endpoint,
    }),
  })
  if (r.status === 410) await sus.unsubscribe()
}

self.addEventListener('install', () => self.skipWaiting())
// sin controlar las ventanas abiertas no se pueden llevar a otra ruta al tocar un aviso
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()))
self.addEventListener('push', (e) => e.waitUntil(muestra(e.data)))
self.addEventListener('notificationclick', (e) => {
  e.notification.close()
  e.waitUntil(abre(e.notification.data?.u))
})
self.addEventListener('pushsubscriptionchange', (e) => e.waitUntil(resuscribe(e)))
