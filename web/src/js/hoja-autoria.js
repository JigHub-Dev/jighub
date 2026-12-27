// La hoja inferior «quién escribió la línea» (.autoria-linea, estilos en codigo.css): la usan la vista de archivo (codigo.js) y
// el diff (islands/diff.jsx). No es modal y solo hay una.

import { sello } from './motivo.js'
import { lengua, tx } from './idioma.js'

const crea = (tag, clase, texto) => {
  const el = document.createElement(tag)
  el.className = clase
  if (texto) el.textContent = texto
  return el
}

// devuelveFoco: la cerró la persona (Cerrar o Esc), así que quien la abrió devuelve el foco al número.
export function cierraHoja(devuelveFoco) {
  const panel = document.querySelector('.autoria-linea')
  if (!panel) return
  panel.remove()
  panel.alCerrar?.(!!devuelveFoco)
}

export function abreHoja(n, alCerrar) {
  cierraHoja()
  const panel = crea('section', 'autoria-linea')
  panel.setAttribute('aria-label', tx(`Who wrote line ${n}`, `Quién escribió la línea ${n}`))
  const cabecera = crea('div', 'autoria-linea-cab')
  const cerrar = crea('button', 'btn btn-pequeno btn-fantasma', tx('Close', 'Cerrar'))
  cerrar.type = 'button'
  cerrar.addEventListener('click', () => cierraHoja(true))
  cabecera.append(crea('span', '', tx(`Line ${n}`, `Línea ${n}`)), cerrar)
  panel.append(cabecera)
  panel.alCerrar = alCerrar
  document.body.append(panel)
  return { panel, cerrar }
}

// El cuerpo de la hoja cuando el cambio llega como datos (el diff); la vista de archivo copia el suyo de la columna.
export function pintaCambio(panel, d) {
  const quien = crea('div', 'autoria-linea-quien')
  const enlace = crea('a', 'bl-n', sello(d))
  enlace.href = d.href
  quien.append(enlace, crea('span', 'bl-ag', d.agent || tx('an agent', 'un agente')))
  if (d.at > 0) {
    const t = new Date(d.at)
    const hora = crea('time', '', t.toLocaleString(lengua(), { dateStyle: 'medium', timeStyle: 'short' }))
    hora.dateTime = t.toISOString()
    quien.append(hora)
  }
  panel.append(quien)
  if (d.motive) panel.append(crea('span', 'bl-mo', d.motive))
}

export const notaHoja = (panel, texto) => panel.appendChild(crea('p', 'mut', texto))

document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape') cierraHoja(true)
})
document.addEventListener('htmx:beforeHistorySave', () => cierraHoja())
