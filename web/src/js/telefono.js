// Ajustes → Teléfono (docs/diseno/telefono.md): registra el service worker y activa los avisos en este dispositivo. El permiso
// se pide solo al pulsar el botón. Sin exportaciones: vale como <script> corriente y como módulo que carga shell.js.
import { DUENO, VISTO, envia, esIOS, estado, huella, porQueNo, suscribe } from './push.js'
import { tx } from './idioma.js'

const $ = (s, r = document) => r.querySelector(s)
const compatible = () => 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window
const usuario = () => $('[data-island=paleta]')?.dataset.usuario || ''
const registra = () => navigator.serviceWorker.register('/sw.js')

async function suscripcion() {
  const registro = await navigator.serviceWorker.getRegistration('/')
  return registro?.pushManager.getSubscription()
}

const di = (seccion, texto) => {
  const p = $('[data-telefono-estado]', seccion)
  if (p && p.textContent !== texto) p.textContent = texto
}

async function pinta() {
  const seccion = $('[data-telefono]')
  if (!seccion?.dataset.clave) return
  let sus = null
  let mia = null
  if (compatible()) {
    sus = await suscripcion()
    if (sus) {
      const h = await huella(sus.endpoint)
      mia = [...document.querySelectorAll('[data-telefono-huella]')].find((f) => f.dataset.telefonoHuella.toLowerCase() === h)
      if (mia) {
        sessionStorage.setItem(VISTO, h)
        localStorage.setItem(DUENO, usuario())
      } else if (sessionStorage.getItem(VISTO) === h) {
        // estaba en la lista y ya no: lo quitaron. Sin esto app.js lo volvería a apuntar.
        await sus.unsubscribe()
        sessionStorage.removeItem(VISTO)
        localStorage.removeItem(DUENO)
      }
    }
  }
  if (mia && !$('[data-telefono-este]', mia)) {
    const marca = document.createElement('span')
    marca.className = 'pill pill-accion'
    marca.dataset.telefonoEste = ''
    marca.textContent = tx('this device', 'este dispositivo')
    const sitio = mia.tagName === 'TR' ? mia.cells[0] : mia
    sitio.append(marca)
  }
  const e = estado({
    compatible: compatible(),
    ios: esIOS(navigator),
    instalado: navigator.standalone === true || matchMedia('(display-mode: standalone)').matches,
    permiso: window.Notification?.permission,
    enLista: Boolean(mia) && !mia.hasAttribute('data-telefono-sin-sesion'), // sin sesión: el botón lo vuelve a atar
  })
  const boton = $('[data-telefono-activar]', seccion)
  if (boton) boton.hidden = !e.boton
  di(seccion, e.texto)
}

async function activa(boton) {
  const seccion = boton.closest('[data-telefono]')
  boton.disabled = true
  try {
    // Lo primero, con el toque aún vigente: iOS no pregunta fuera de él.
    const permiso = await Notification.requestPermission()
    if (permiso === 'denied') return await pinta()
    if (permiso !== 'granted') return di(seccion, tx('Permission was not granted. Press again so the browser asks.', 'No se dio el permiso. Pulsa otra vez para que el navegador lo pregunte.'))
    di(seccion, tx('Turning on notifications…', 'Activando los avisos…'))
    await registra()
    const registro = await navigator.serviceWorker.ready
    const status = await envia(await suscribe(registro.pushManager, seccion.dataset.clave), navigator)
    if (status !== 204) return di(seccion, porQueNo(status))
    localStorage.setItem(DUENO, usuario())
    location.reload() // la lista la pinta el servidor
  } catch {
    di(seccion, tx('Could not turn them on in this browser. Reload the page and try again.', 'No se pudo activar en este navegador. Recarga la página y reintenta.'))
  } finally {
    boton.disabled = false
  }
}

function arranca() {
  document.addEventListener('click', (e) => {
    const boton = e.target.closest?.('[data-telefono-activar]')
    if (boton && compatible()) activa(boton)
  })
  const mira = () => pinta().catch(() => {})
  const empieza = () => {
    if ($('[data-telefono]') && compatible()) registra().catch(() => {})
    mira()
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', empieza)
  else empieza()
  document.addEventListener('htmx:afterSettle', mira)
  document.addEventListener('visibilitychange', () => !document.hidden && mira()) // al volver de cambiar el permiso
}

const jighub = (window.jighub = window.jighub || {})
if (!jighub.telefono) {
  jighub.telefono = true
  arranca()
}
