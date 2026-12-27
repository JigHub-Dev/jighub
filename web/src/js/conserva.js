// Formularios que el navegador envía por su cuenta (form[data-conserva], sin htmx): el editor, renombrar y eliminar, revertir,
// colecciones y el diseño del perfil.
//  - Antes de salir de la página se pregunta si la sesión sigue (/ajustes/sesion). Si no, no se envía nada.
//  - Lo escrito se guarda en este navegador, por cuenta y por archivo, y vuelve solo al reabrir el formulario. Se borra cuando
//    el servidor dice que entró (cookie jighub_entro, internal/web/envio.go).
// Los campos secretos y los archivos no se guardan nunca.

import { tx } from './idioma.js'
import { retiraResultado } from './resultado.js'

export const PREFIJO = 'jighub:conserva:'
const ENVIADO = 'jighub:enviado'
const DIAS = 7
export const TOPE = 1_500_000 // caracteres de la copia: un archivo de 1 MiB cabe

const NUNCA_TIPO = new Set(['password', 'file', 'submit', 'button', 'reset', 'image'])
const NUNCA_NOMBRE = /secret|token|clave|password|csrf|passkey|codigo/i
// Lo oculto que dice sobre qué versión se escribió: se repone con el texto para que guardar no pise lo que entró después.
const VERSION = /^(base|hash|huella|ruta_orig|eol)$/

// En un desplegable no se escribe nada secreto aunque su nombre lo parezca (al repartir, el nombre es la ruta del archivo).
export const guardable = (c) => !!c.name && !NUNCA_TIPO.has(c.type) && (c.type === 'select-one' || !NUNCA_NOMBRE.test(c.name))
const marcable = (c) => c.type === 'checkbox' || c.type === 'radio'

export const toma = (form) => [...form.elements].filter(guardable).map((c) => [c.name, c.value, !!c.checked])

// pareja da, para cada campo del formulario, lo guardado con su nombre y en su orden.
function* pareja(form, campos) {
  const vistos = new Map()
  for (const c of form.elements) {
    if (!guardable(c)) continue
    const n = vistos.get(c.name) || 0
    vistos.set(c.name, n + 1)
    const g = campos.filter((x) => x[0] === c.name)[n]
    if (g) yield [c, g[1], g[2]]
  }
}

// repone deja en el formulario lo guardado. Devuelve null si ya era igual, o las versiones de entonces y de ahora.
export function repone(form, campos) {
  const pares = [...pareja(form, campos)]
  const distinto = pares.some(([c, v, m]) => (marcable(c) ? c.checked !== m : c.type !== 'hidden' && c.value !== v))
  if (!distinto) return null
  const base = pares.find(([c]) => c.name === 'base')
  const de = base ? { antes: base[1], ahora: base[0].value } : {}
  for (const [c, v, m] of pares) {
    if (marcable(c)) c.checked = m
    else if (c.type !== 'hidden' || VERSION.test(c.name)) c.value = v
  }
  return de
}

// Repone y lo dice con «input», para que se entere quien pinta a partir del campo (la vista previa del editor).
export function reponeYAvisa(form, campos) {
  const de = repone(form, campos)
  if (de) for (const c of form.elements) if (guardable(c) && c.type !== 'hidden') c.dispatchEvent(new Event('input', { bubbles: true }))
  return de
}

export const clave = (accion, marca, usuario) => (usuario ? `${PREFIJO}${accion}:${marca}:${usuario}` : null)

function arranca() {
  const usuario = () => document.querySelector('[data-island=paleta]')?.dataset.usuario || ''
  const claveDe = (f) => clave(new URL(f.action, location.href).pathname, f.dataset.conserva, usuario())
  const temporizadores = new Map()
  let avisado = false

  const guarda = (f) => {
    clearTimeout(temporizadores.get(f))
    const k = claveDe(f)
    if (!k) return
    try {
      const d = JSON.stringify({ campos: toma(f), hasta: Date.now() + DIAS * 864e5 })
      if (d.length > TOPE) throw new Error('grande')
      localStorage.setItem(k, d)
    } catch {
      try {
        localStorage.removeItem(k) // una copia vieja haría creer que es la de ahora
      } catch {}
      if (!avisado)
        window.jighub.toast(
          tx('A copy of what you’re writing couldn’t be saved (it’s too large or the browser won’t allow it). Copy it before leaving the page.', 'No se pudo guardar una copia de lo que escribes (es demasiado grande o el navegador no deja). Cópialo antes de salir de la página.'),
          'peligro',
        )
      avisado = true
    }
  }

  const avisaRecuperado = (f, de, original) => {
    const p = document.createElement('p')
    p.className = 'prop-alerta'
    p.setAttribute('role', 'status')
    const s = document.createElement('span')
    const movido = de.antes && de.antes !== de.ahora
    s.textContent =
      tx('We restored what you wrote and hadn’t saved.', 'Recuperamos lo que escribiste y no se había guardado.') +
      (!movido
        ? ''
        : f.hasAttribute('data-sin-tronco') // en el wiki «base» es la revisión de la página
          ? tx(' The page has changed since you started: nothing gets overwritten without showing you the difference.', ' La página cambió desde que empezaste: nada se pisa sin enseñarte la diferencia.')
          : tx(` The trunk has moved since then (from @${de.antes} to @${de.ahora}): if the file changed, you’ll see the conflict when you save and nothing gets overwritten.`, ` El tronco avanzó desde entonces (de @${de.antes} a @${de.ahora}): si el archivo cambió, al guardar verás el conflicto y no se pisa nada.`))
    const b = document.createElement('button')
    b.type = 'button'
    b.className = 'btn'
    b.textContent = tx('Discard', 'Descartar')
    b.addEventListener('click', () => {
      reponeYAvisa(f, original)
      clearTimeout(temporizadores.get(f)) // después de avisar: ese «input» no debe guardar el original como copia
      try {
        localStorage.removeItem(claveDe(f))
      } catch {}
      p.remove()
    })
    p.append(s, b)
    f.prepend(p)
  }

  const carga = () => {
    let enviado = null
    let entro = ''
    try {
      enviado = sessionStorage.getItem(ENVIADO)
      // En «confirmar quién eres» el envío sigue pendiente: la copia se borra cuando entre de verdad.
      if (!document.querySelector('.conf-seguir, form[action="/ajustes/confirmar"] [name="accion"]')) sessionStorage.removeItem(ENVIADO)
    } catch {}
    entro = document.cookie.match(/(?:^|; )jighub_entro=(si|no)/)?.[1] || ''
    if (entro) document.cookie = 'jighub_entro=; path=/; max-age=0'
    try {
      if (entro === 'si' && enviado) localStorage.removeItem(enviado)
    } catch {}
    for (const f of document.querySelectorAll('form[data-conserva]:not([data-recuperado])')) {
      f.dataset.recuperado = '1'
      const k = claveDe(f)
      // La página que responde a un envío ya trae lo escrito (y quizá un conflicto): no se toca. Salvo un rechazo que redirige.
      if (!k || (k === enviado && entro !== 'no')) continue
      try {
        const d = JSON.parse(localStorage.getItem(k) || 'null')
        if (!d || d.hasta < Date.now()) {
          if (d) localStorage.removeItem(k)
          continue
        }
        const original = toma(f)
        const de = reponeYAvisa(f, d.campos)
        if (!de) continue
        avisaRecuperado(f, de, original)
      } catch {}
    }
  }

  document.addEventListener('input', (e) => {
    const f = e.target?.form
    if (!f?.matches('form[data-conserva]')) return
    clearTimeout(temporizadores.get(f))
    temporizadores.set(f, setTimeout(() => guarda(f), 500))
  })

  let preguntando = false
  // En captura: hasta saber que hay sesión, el envío no llega a nadie más.
  document.addEventListener(
    'submit',
    async (e) => {
      const f = e.target
      if (!f?.matches?.('form[data-conserva]')) return
      if (f.dataset.sesion) {
        guarda(f)
        try {
          sessionStorage.setItem(ENVIADO, claveDe(f) || '')
        } catch {}
        document.cookie = 'jighub_conserva=1; path=/; max-age=300; samesite=lax'
        return
      }
      e.preventDefault()
      e.stopPropagation()
      guarda(f)
      if (preguntando) return
      preguntando = true
      const quien = usuario()
      const no = (texto, enlace) => {
        retiraResultado(document)
        window.jighub.toast(`${texto} ${tx('Nothing was sent: what you wrote is still here.', 'No se envió nada: lo que escribiste sigue aquí.')}`, 'peligro', enlace)
      }
      const entrar = { texto: tx('Sign in', 'Entrar'), href: '/entrar' }
      try {
        const r = await fetch('/ajustes/sesion', { cache: 'no-store', credentials: 'same-origin' })
        const ahora = r.headers.get('Jighub-Usuario')
        if (r.status === 401) no(tx('Your session expired. Sign in in another tab and send it again.', 'Tu sesión venció. Entra en otra pestaña y vuelve a enviarlo.'), entrar)
        else if (r.status !== 204) no(tx(`The server answered ${r.status}. Try again in a few seconds.`, `El servidor respondió ${r.status}. Reintenta en unos segundos.`))
        else if (quien && ahora !== quien) no(tx(`You’re now signed in with another account. Sign in as ${quien} in another tab.`, `Ahora la sesión es de otra cuenta. Entra como ${quien} en otra pestaña.`), entrar)
        else {
          f.dataset.sesion = '1'
          try {
            f.requestSubmit(e.submitter)
          } finally {
            delete f.dataset.sesion
          }
        }
      } catch {
        no(tx('No connection to the server. Try again when it’s back.', 'Sin conexión con el servidor. Reintenta cuando vuelva.'))
      } finally {
        preguntando = false
      }
    },
    true,
  )

  document.addEventListener('htmx:load', carga)
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', carga)
  else carga()
}

if (typeof document !== 'undefined') arranca()
