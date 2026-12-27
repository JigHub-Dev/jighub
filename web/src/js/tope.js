// El tope de un comentario o una descripción se cuenta en bytes en el servidor (conv.MaxBody, 40 KiB) y maxlength cuenta
// caracteres: con acentos o emojis se pasa sin que el navegador diga nada. Aquí el formulario no sale y dice cuánto sobra.

import { retiraResultado } from './resultado.js'
import { tx, cifra } from './idioma.js'

const TOPE = 40 * 1024
const CAMPOS = 'textarea[maxlength="40000"]'

export const sobran = (texto) => Math.max(0, new TextEncoder().encode(texto.trim()).length - TOPE)

if (typeof document !== 'undefined')
  // En captura: se detiene antes de que htmx lo mande y de que se dé el borrador por enviado.
  document.addEventListener(
    'submit',
    (e) => {
      for (const t of e.target?.querySelectorAll?.(CAMPOS) || []) {
        const n = sobran(t.value)
        if (!n) continue
        e.preventDefault()
        e.stopImmediatePropagation()
        retiraResultado(document)
        window.jighub.toast(tx('Not sent: the text is %s bytes over the 40 KiB limit (an accented letter or an emoji takes more than one). Shorten it.', 'No se envió: el texto pasa del tope de 40 KiB por %s bytes (un acento o un emoji ocupan más de uno). Acórtalo.').replace('%s', cifra(n)), 'peligro')
        t.focus()
        return
      }
    },
    true,
  )
