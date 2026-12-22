// Vuelve a atar, una vez por pestaña, la suscripción de avisos que ya tenga este navegador: al cerrar la sesión el dispositivo
// deja de recibir y, al volver a entrar, hay que decírselo al servidor. No pide permiso ni dice nada. Solo lo hace para la
// cuenta que activó los avisos aquí: en un navegador compartido, entrar con otra no la apunta sin que lo pida.
import { DUENO, REATADO, VISTO, envia, suscribe } from './push.js'

export async function reata({ usuario, local, sesion, nav, permiso, pide = fetch, tz }) {
  if (!usuario) {
    // sin sesión a la vista: la próxima entrada vuelve a atar
    sesion.removeItem(REATADO)
    sesion.removeItem(VISTO)
    return
  }
  if (sesion.getItem(REATADO) === usuario || local.getItem(DUENO) !== usuario) return
  if (!nav.serviceWorker || permiso() !== 'granted') return
  sesion.setItem(REATADO, usuario)
  const registro = await nav.serviceWorker.getRegistration('/')
  const vieja = await registro?.pushManager?.getSubscription()
  if (!vieja) return
  const r = await pide('/push/clave', { credentials: 'same-origin' })
  if (!r.ok) return
  const { clave } = await r.json()
  const sus = await suscribe(registro.pushManager, clave)
  const anterior = sus.endpoint === vieja.endpoint ? undefined : vieja.endpoint // cambió la clave de la instalación
  if ((await envia(sus, nav, pide, tz, true, anterior)) !== 410) return
  local.removeItem(DUENO) // ya no está en la lista: este navegador deja de intentarlo
  await sus.unsubscribe()
}

if (typeof document !== 'undefined') {
  const mira = () => {
    try {
      reata({
        usuario: document.querySelector('[data-island=paleta]')?.dataset.usuario || '',
        local: localStorage,
        sesion: sessionStorage,
        nav: navigator,
        permiso: () => window.Notification?.permission,
      }).catch(() => {})
    } catch {
      /* sin almacenamiento no hay nada que reatar */
    }
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', mira)
  else mira()
  document.addEventListener('htmx:afterSettle', mira) // entrar puede no recargar la página
}
