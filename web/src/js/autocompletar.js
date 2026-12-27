// Autocompletar `@` y `#` en las cajas de texto (docs/diseno/AUTOCOMPLETAR.md). Lo carga shell.js al entrar en un cuadro de
// texto; sin JavaScript la caja es un textarea corriente. El foco no sale de la caja: la lista se recorre con las flechas
// (aria-activedescendant), Intro o Tab insertan y Escape la cierra. Qué se sugiere lo decide el servidor (internal/web/autocompletar.go).

import { tx, txn } from './idioma.js'
// Cajas cuyo texto avisa y enlaza: comentarios, descripciones, revisiones y las del diff.
const CAMPOS = 'textarea[name="body"], textarea#p-desc, textarea#d-texto, textarea#lote-resumen, [data-island="diff"] textarea'
const SUJETOS = { issues: 'issue', propuestas: 'proposal', discusiones: 'discussion', cambio: 'land' }
const ESPERA = 150

// contexto dice de qué proyecto y sujeto se escribe según la dirección de la página, o null fuera de una conversación.
export function contexto(ruta) {
  const m = ruta.match(/^\/([^/]+)\/([^/]+)\/(issues|propuestas|discusiones|cambio)(?:\/([^/]+))?/)
  if (!m) return null
  return { base: `/${m[1]}/${m[2]}`, de: SUJETOS[m[3]], n: /^\d+$/.test(m[4] || '') ? m[4] : '' }
}

// Lo que puede ir delante de la marca, como lo lee internal/md: nada que la una a una palabra, una ruta o un correo.
const DELANTE = '(?:^|[^\\p{L}\\p{N}_@/#&:.\\\\-])'
// Con `organización/` delante se está escribiendo un equipo.
const ARROBA = new RegExp(DELANTE + '@((?:[a-zA-Z0-9-]{1,39}/)?[a-zA-Z0-9-]{0,39})$', 'u')
const ALMOHADILLA = new RegExp(DELANTE + '((?:[a-z0-9](?:[a-z0-9._-]*[a-z0-9])?)?)#([\\p{L}\\p{N}]{0,40})$', 'u')

// disparador mira lo escrito justo antes del cursor: {signo, q, proyecto, desde} o null si ahí no se está escribiendo una
// mención ni una referencia (tampoco dentro de código, donde no avisan ni enlazan).
export function disparador(texto, pos) {
  if (/^[\p{L}\p{N}_]/u.test(texto.slice(pos, pos + 2))) return null // en medio de una palabra
  const antes = texto.slice(0, pos)
  if ((antes.match(/^[ \t]*(```|~~~)/gm) || []).length % 2) return null
  const linea = antes.slice(antes.lastIndexOf('\n') + 1)
  if ((linea.split('`').length - 1) % 2) return null
  let m = linea.match(ARROBA)
  if (m) return /^\d+$/.test(m[1]) ? null : { signo: '@', q: m[1], proyecto: '', desde: pos - m[1].length - 1 } // @12 es un cambio
  m = linea.match(ALMOHADILLA)
  return m ? { signo: '#', q: m[2], proyecto: m[1], desde: pos - m[2].length - 1 - m[1].length } : null
}

const igual = (a, b) => !!a && !!b && a.signo === b.signo && a.q === b.q && a.proyecto === b.proyecto && a.desde === b.desde

function arranca() {
  let caja = null // textarea con la lista
  let lista = null
  let voz = null
  let token = null
  let opciones = []
  let activa = -1
  let reloj = 0
  let pedido = null

  const cierra = () => {
    clearTimeout(reloj)
    pedido?.abort()
    pedido = null
    lista?.remove()
    lista = null
    if (caja) for (const a of ['aria-autocomplete', 'aria-controls', 'aria-haspopup', 'aria-activedescendant']) caja.removeAttribute(a)
    if (voz) voz.textContent = ''
    opciones = []
    activa = -1
    token = null
    caja = null
  }

  const anuncia = (texto) => {
    if (!voz?.isConnected) {
      voz = document.createElement('p')
      voz.className = 'sr'
      voz.setAttribute('role', 'status')
      ;(caja.closest('dialog') || document.body).append(voz)
    }
    voz.textContent = texto
  }

  // Dónde está el cursor dentro de la caja: se repite el texto hasta él en un bloque con la misma letra y ancho.
  const cursor = (t, pos) => {
    const estilo = getComputedStyle(t)
    const copia = document.createElement('div')
    for (const p of ['box-sizing', 'width', 'font', 'letter-spacing', 'line-height', 'padding', 'border-width', 'border-style', 'text-indent', 'tab-size', 'word-spacing'])
      copia.style.setProperty(p, estilo.getPropertyValue(p))
    Object.assign(copia.style, { position: 'absolute', visibility: 'hidden', top: '0', left: '-9999px', whiteSpace: 'pre-wrap', overflowWrap: 'break-word' })
    copia.textContent = t.value.slice(0, pos)
    const marca = document.createElement('span')
    marca.textContent = '\u200b'
    copia.append(marca)
    document.body.append(copia)
    const y = marca.offsetTop
    const alto = marca.offsetHeight || 20
    copia.remove()
    return { y: y - t.scrollTop, alto }
  }

  const coloca = () => {
    if (!lista || !caja?.isConnected) return cierra()
    const r = caja.getBoundingClientRect()
    const { y, alto } = cursor(caja, caja.selectionStart)
    const linea = Math.min(Math.max(r.top + y, r.top), r.bottom - alto)
    const vista = window.visualViewport
    const fondo = vista ? vista.offsetTop + vista.height : window.innerHeight
    const ancho = Math.min(416, r.width, document.documentElement.clientWidth - 16)
    lista.style.width = `${ancho}px`
    lista.style.left = `${Math.max(8, Math.min(r.left, document.documentElement.clientWidth - ancho - 8))}px`
    const h = lista.offsetHeight
    const debajo = linea + alto + 4
    lista.style.top = `${debajo + h > fondo && linea - h - 4 > 0 ? linea - h - 4 : debajo}px`
  }

  const marca = (i) => {
    activa = i
    ;[...lista.children].forEach((o, n) => o.setAttribute('aria-selected', String(n === i)))
    const o = lista.children[i]
    if (o) {
      caja.setAttribute('aria-activedescendant', o.id)
      o.scrollIntoView({ block: 'nearest' })
    } else caja.removeAttribute('aria-activedescendant')
  }

  const inserta = (i) => {
    const t = caja
    const o = opciones[i]
    if (!t || !o || !token) return
    const fin = t.selectionStart
    const espacio = /^\s/.test(t.value.slice(fin)) ? '' : ' '
    t.focus()
    t.setRangeText(o.v + espacio, token.desde, fin, 'end')
    cierra()
    t.dispatchEvent(new Event('input', { bubbles: true })) // borradores (envio.js) y el estado de la isla
  }

  const pinta = (t, nuevas) => {
    lista?.remove()
    opciones = nuevas
    lista = document.createElement('div')
    lista.id = 'autocompletar-lista'
    lista.className = 'autocompletar'
    lista.setAttribute('role', 'listbox')
    lista.setAttribute('aria-label', token.signo === '@' ? tx('People, teams and agents', 'Personas, equipos y agentes') : tx('Issues and proposals', 'Issues y propuestas'))
    nuevas.forEach((s, i) => {
      const o = document.createElement('div')
      o.id = `autocompletar-${i}`
      o.className = 'autocompletar-op'
      o.setAttribute('role', 'option')
      for (const [etiqueta, texto] of [['b', s.v], ['span', s.d], ['small', s.k]]) {
        if (!texto) continue
        const e = document.createElement(etiqueta)
        e.textContent = texto
        o.append(e, ' ')
      }
      o.addEventListener('click', () => inserta(i))
      lista.append(o)
    })
    // Tocar o pulsar en la lista no le quita el foco a la caja (ni cierra el teclado del teléfono).
    for (const tipo of ['pointerdown', 'mousedown']) lista.addEventListener(tipo, (e) => e.preventDefault())
    ;(t.closest('dialog') || document.body).append(lista)
    t.setAttribute('aria-autocomplete', 'list')
    t.setAttribute('aria-haspopup', 'listbox')
    t.setAttribute('aria-controls', lista.id)
    coloca()
    marca(token.q ? 0 : -1) // con la marca sola, Intro y Tab siguen haciendo lo de siempre
    anuncia(
      txn(nuevas.length, ['One suggestion. Arrows to choose, Enter to insert.', '%s suggestions. Arrows to choose, Enter to insert.'], ['Una sugerencia. Flechas para elegir, Intro para insertar.', '%s sugerencias. Flechas para elegir, Intro para insertar.']),
    )
  }

  const pide = async (t, ctx, tk) => {
    pedido?.abort()
    const este = (pedido = new AbortController())
    const p = new URLSearchParams({ s: tk.signo, q: tk.q })
    if (tk.signo === '#') p.set('p', tk.proyecto)
    else {
      p.set('de', ctx.de)
      p.set('n', ctx.n)
    }
    try {
      const r = await fetch(`${ctx.base}/autocompletar?${p}`, { headers: { Accept: 'application/json' }, signal: este.signal })
      if (!r.ok) return cierra() // sin permiso o con demasiadas peticiones: se sigue escribiendo sin lista
      const { s } = await r.json()
      if (este !== pedido || caja !== t || !igual(disparador(t.value, t.selectionStart), tk)) return
      if (!s?.length) return cierra()
      token = tk
      pinta(t, s)
    } catch {
      if (este === pedido) cierra()
    }
  }

  document.addEventListener(
    'input',
    (e) => {
      const t = e.target
      if (!(t instanceof HTMLTextAreaElement) || !t.matches(CAMPOS)) return
      const ctx = contexto(location.pathname)
      const tk = ctx && t.selectionStart === t.selectionEnd ? disparador(t.value, t.selectionStart) : null
      if (!tk) return cierra()
      if (caja !== t) cierra()
      caja = t
      clearTimeout(reloj)
      // La lista anterior ya no vale para lo escrito: Intro no inserta de ella.
      if (lista) marca(-1)
      token = null
      reloj = setTimeout(() => pide(t, ctx, tk), ESPERA)
    },
    true,
  )

  // En captura: antes que el atajo de enviar y que las teclas propias de la caja del diff.
  document.addEventListener(
    'keydown',
    (e) => {
      if (!caja || e.target !== caja || e.isComposing || e.keyCode === 229) return
      if (e.ctrlKey || e.metaKey || e.altKey) {
        if (e.key === 'Enter') cierra()
        return
      }
      const consume = () => {
        e.preventDefault()
        e.stopPropagation()
      }
      if (e.key === 'Escape') {
        if (lista) consume()
        return cierra()
      }
      if (['ArrowLeft', 'ArrowRight', 'Home', 'End', 'PageUp', 'PageDown'].includes(e.key)) return cierra()
      if (!lista) return
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        consume()
        const n = opciones.length
        marca(activa < 0 ? (e.key === 'ArrowDown' ? 0 : n - 1) : (activa + (e.key === 'ArrowDown' ? 1 : n - 1)) % n)
      } else if ((e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey && activa >= 0 && token) {
        if (opciones[activa].v === caja.value.slice(token.desde, caja.selectionStart)) return cierra() // ya está escrito entero
        consume()
        inserta(activa)
      }
    },
    true,
  )

  document.addEventListener('focusout', (e) => e.target === caja && cierra())
  document.addEventListener('click', (e) => e.target === caja && cierra())
  document.addEventListener('submit', cierra, true)
  document.addEventListener('htmx:beforeSwap', () => caja && !caja.isConnected && cierra())
  document.addEventListener('htmx:afterSwap', () => caja && !caja.isConnected && cierra())
  const recoloca = () => lista && requestAnimationFrame(() => lista && coloca())
  window.addEventListener('scroll', (e) => e.target !== lista && recoloca(), true)
  window.addEventListener('resize', recoloca)
  window.visualViewport?.addEventListener('resize', recoloca)
}

if (typeof document !== 'undefined') arranca()
