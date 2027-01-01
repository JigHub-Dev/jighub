// Comportamiento del shell: tema, cabecera, atajos, avisos, foco tras navegar y carga de islas bajo demanda.
// Todo se engancha al documento (delegación), así sobrevive a los intercambios de htmx.
import { muestraSecreto } from './secreto.js'
import { tx } from './idioma.js'
import { anclaDeHash } from './ancla.js'
import { enfocaError, errorTrasEnvio } from './navegacion.js'
import { estilosListos } from './estilos.js'
import { tocaReatar } from './push.js'

const $ = (s, r = document) => r.querySelector(s)
const $$ = (s, r = document) => [...r.querySelectorAll(s)]
const H = document.documentElement
const enCampo = (t) => t?.closest?.('input,textarea,select,[contenteditable],dialog')

const jighub = (window.jighub = window.jighub || {})

// ---------- tema: sistema | claro | oscuro ----------
// El script en línea de <head> ya aplicó data-tema antes de pintar. Aquí se guarda la elección en
// localStorage y en la cookie jighub_tema, que el servidor puede leer para pintar el tema correcto desde el primer byte.
const guardaTema = (t) => {
  if (t === 'sistema') {
    localStorage.removeItem('jighub_tema')
    H.removeAttribute('data-tema')
    document.cookie = 'jighub_tema=; path=/; max-age=0; SameSite=Lax'
  } else {
    localStorage.setItem('jighub_tema', t)
    H.dataset.tema = t
    document.cookie = `jighub_tema=${t}; path=/; max-age=31536000; SameSite=Lax`
  }
  pintaTema()
}
const pintaTema = () => {
  const t = H.dataset.tema === 'claro' || H.dataset.tema === 'oscuro' ? H.dataset.tema : 'sistema'
  for (const b of $$('[data-tema-set]')) b.setAttribute('aria-pressed', b.dataset.temaSet === t)
  fuentesPorTema()
}
// Los <picture> de un README y el theme-color siguen el tema elegido. El servidor ya los pinta así: esto es para cambiarlo
// sin recargar.
const fuentesPorTema = () => {
  const t = H.dataset.tema
  for (const s of $$('source[data-esquema], meta[data-esquema]')) {
    const e = s.dataset.esquema
    const m = t === 'claro' || t === 'oscuro' ? ((t === 'oscuro') === (e === 'dark') ? 'all' : 'not all') : `(prefers-color-scheme: ${e})`
    if (s.getAttribute('media') !== m) s.setAttribute('media', m)
  }
}
addEventListener('htmx:load', fuentesPorTema)
jighub.tema = guardaTema

// ---------- ancho de la pantalla: el servidor no manda lo que va oculto ----------
// La cookie solo dice «estrecho» o «ancho», con la media query de arbol.css. Se reescribe antes de cada petición: con dos
// ventanas de anchos distintos, cada una pide lo suyo.
const estrecho = matchMedia('(max-width: 900px)')
const apuntaAncho = () => {
  document.cookie = `jighub_pantalla=${estrecho.matches ? 'estrecho' : 'ancho'}; path=/; max-age=31536000; SameSite=Lax`
}
apuntaAncho()
estrecho.addEventListener('change', apuntaAncho)
document.addEventListener('htmx:beforeSend', apuntaAncho)

// ---------- atajos de una sola tecla (WCAG 2.1.4): se pueden apagar desde el diálogo de ayuda ----------
// Los demás archivos preguntan jighub.atajos() antes de reaccionar a una letra o símbolo sin modificadores.
const leeAtajos = () => localStorage.getItem('jighub_atajos') !== '0'
jighub.atajos = leeAtajos
const pintaAtajos = () => $$('[data-atajos-toggle]').forEach((c) => (c.checked = leeAtajos()))
document.addEventListener('change', (e) => {
  const c = e.target.closest?.('[data-atajos-toggle]')
  if (c) localStorage.setItem('jighub_atajos', +c.checked)
})

// ---------- controles que se aplican al cambiarlos (data-auto) ----------
// El formulario puede llevar un campo «foco» para volver al mismo control; data-auto-marca marca antes esa casilla.
document.addEventListener('change', (e) => {
  const c = e.target
  if (!c.matches?.('[data-auto]') || !c.form) return
  const marca = c.dataset.autoMarca && c.form.elements[c.dataset.autoMarca]
  if (marca) marca.checked = true
  if (c.form.elements.foco) c.form.elements.foco.value = c.id
  c.form.requestSubmit()
})

// ---------- cabecera: menús y tiras de pestañas ----------
const MENUS = 'details.menu-mas[open], details.iss-menu[open], details.reac-mas[open]'
const cierraMenus = (salvo) => {
  for (const d of $$(MENUS)) if (!salvo || !d.contains(salvo)) d.open = false
}

// En pantallas estrechas las pestañas son una tira que se desliza: la activa queda a la vista y data-mas dice hacia dónde sigue.
// Las tiras de la cabecera desvanecen un envoltorio [data-tira]; las .tabs y las tablas anchas se desplazan y se marcan a sí mismas.
const SE_MARCAN = '.tabs, .prosa table, .tabla-envoltura'
const bordes = (tira) => {
  const c = tira.matches(SE_MARCAN) ? tira : tira.firstElementChild
  const max = c.scrollWidth - c.clientWidth
  tira.dataset.mas = [c.scrollLeft > 1 ? 'antes' : '', c.scrollLeft < max - 1 ? 'despues' : ''].join(' ').trim()
}
const ajustaTiras = () => {
  for (const t of $$(`[data-tira], ${SE_MARCAN}`)) {
    const c = t.matches(SE_MARCAN) ? t : t.firstElementChild
    const a = t.matches('[data-tira], .tabs') && c.querySelector('[aria-current]')
    if (a) {
      const caja = c.getBoundingClientRect()
      const r = a.getBoundingClientRect()
      if (r.left < caja.left + 32 || r.right > caja.right - 32) c.scrollLeft += r.left - caja.left - (caja.width - r.width) / 2
    }
    bordes(t)
  }
}
document.addEventListener('scroll', (e) => {
  if (e.target.matches?.(SE_MARCAN)) return bordes(e.target)
  const t = e.target.parentElement
  if (t?.matches?.('[data-tira]')) bordes(t)
}, true)
window.addEventListener('resize', ajustaTiras)

// ---------- avisos ----------
const ICONO = { ok: 'circle-check', peligro: 'triangle-alert', info: 'info' }
// Un fallo no se va solo: se cierra a mano (hay que poder leerlo y hacer lo que dice). El mismo no sale dos veces.
jighub.toast = (msg, tipo = 'info', enlace = null) => {
  const cont = $('#toasts')
  if (!cont || [...cont.children].some((c) => c.querySelector('span')?.textContent === msg)) return
  const t = document.createElement('div')
  t.className = 'toast ' + tipo
  const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg')
  svg.setAttribute('class', 'i')
  svg.setAttribute('aria-hidden', 'true')
  const use = document.createElementNS('http://www.w3.org/2000/svg', 'use')
  use.setAttribute('href', (cont.dataset.iconos || '') + '#' + (ICONO[tipo] || ICONO.info))
  svg.append(use)
  const s = document.createElement('span')
  s.textContent = msg
  t.append(svg, s)
  if (enlace) {
    const a = document.createElement('a')
    a.href = enlace.href
    a.target = '_blank' // en otra pestaña: irse de esta se llevaría lo escrito
    a.textContent = enlace.texto
    t.append(a)
  }
  cont.append(t)
  while (cont.children.length > 3) cont.firstChild.remove()
  if (tipo === 'peligro') {
    const b = document.createElement('button')
    b.type = 'button'
    b.className = 'btn'
    b.textContent = tx('Close', 'Cerrar')
    b.addEventListener('click', () => t.remove())
    t.append(b)
    return
  }
  setTimeout(() => {
    t.dataset.sale = '1'
    setTimeout(() => t.remove(), 200)
  }, 4000)
}

// Avisos solo para lectores de pantalla (cambios en vivo que no merecen un toast visible).
jighub.anuncia = (msg) => {
  const r = $('#jh-anuncios')
  if (r) (r.textContent = '', setTimeout(() => (r.textContent = msg), 50))
}

// Lo que llega en un fragmento y hay que decir lleva data-anuncia: se dice ese texto o, si va vacío, el del elemento. La región
// viva no puede ir dentro de lo que se reemplaza. Navegar (boost) no anuncia.
document.addEventListener('htmx:afterSettle', (e) => {
  const el = e.detail.elt
  if (e.detail.boosted || !el?.matches) return
  const a = el.matches('[data-anuncia]') ? el : el.querySelector('[data-anuncia]')
  if (a) jighub.anuncia(a.dataset.anuncia || a.textContent.trim().replace(/\s+/g, ' '))
})

// ---------- copiar ----------
const copia = async (texto, aviso) => {
  try {
    await navigator.clipboard.writeText(texto)
    jighub.toast(aviso || tx('Link copied', 'Enlace copiado'), 'ok')
  } catch {
    jighub.toast(tx('Could not copy: do it by hand.', 'No se pudo copiar: hazlo a mano.'), 'peligro')
  }
}
// El contenido de un archivo se pide al pulsar. A ClipboardItem se le da la promesa porque Safari solo deja escribir si la
// llamada sale del clic. Una respuesta redirigida (la página de entrar) no es el archivo.
const copiaArchivo = async (url, aviso) => {
  const datos = fetch(url, { credentials: 'same-origin' }).then((r) => {
    if (!r.ok || r.redirected) throw new Error(r.status)
    return r.text()
  })
  try {
    if (window.ClipboardItem && navigator.clipboard.write) {
      await navigator.clipboard.write([new ClipboardItem({ 'text/plain': datos.then((t) => new Blob([t], { type: 'text/plain' })) })])
    } else await navigator.clipboard.writeText(await datos)
    jighub.toast(aviso, 'ok')
  } catch {
    jighub.toast(tx('Could not copy: download the file.', 'No se pudo copiar: descarga el archivo.'), 'peligro')
  }
}
document.addEventListener('click', (e) => {
  const ar = e.target.closest?.('[data-copiar-archivo]')
  if (ar) return copiaArchivo(ar.dataset.copiarArchivo, ar.dataset.copiado)
  const cp = e.target.closest?.('[data-copiar-enlace]')
  if (cp) return copia(location.origin + cp.dataset.base + location.hash, cp.dataset.copiado)
  const fijo = e.target.closest?.('[data-copiar],[data-copiar-lista]')
  // data-copiar lleva una ruta del sitio (se le pone el origen) o, si no empieza por «/», un texto que se copia tal cual;
  // data-copiar-lista copia la lista de su sección línea a línea (los códigos de recuperación no se repiten en el HTML)
  if (!fijo) return
  fijo.closest('.com-menu')?.removeAttribute('open')
  const d = fijo.dataset
  let x = d.copiar
  // data-copiar-ancla añade las líneas elegidas (#L3-L9): al enlace en Markdown, o como --lineas a una orden de jh.
  const tramo = d.copiarAncla && /^#L(\d+)(?:-L(\d+))?$/.exec(location.hash)
  if (tramo) x = d.copiarAncla === 'md' ? x.replace(/\)$/, () => location.hash + ')') : `${x} --lineas ${tramo[1]}${tramo[2] ? '-' + tramo[2] : ''}`
  copia(x == null ? fijo.closest('section').querySelector('ul').innerText : (x[0] == '/' ? location.origin : '') + x, d.copiado)
})

// ---------- clics ----------
const abreAyuda = () => {
  const d = $('#ayuda')
  if (d && !d.open) d.showModal()
}
document.addEventListener('click', (e) => {
  const t = e.target
  // «Volver» de una página de rechazo: atrás en el historial conserva lo escrito; sin historial, sigue el enlace.
  if (t.closest('[data-volver]') && history.length > 1 && !(e.metaKey || e.ctrlKey || e.shiftKey)) {
    e.preventDefault()
    return history.back()
  }
  const tema = t.closest('[data-tema-set]')
  if (tema) return guardaTema(tema.dataset.temaSet)
  cierraMenus(t)
  if (t.closest('.cab a[href], .cab [data-paleta]')) cierraMenus()
  if (t.closest('[data-ayuda]')) return abreAyuda()
  const cerrar = t.closest('[data-cerrar-dialogo]')
  if (cerrar) cerrar.closest('dialog').close()
})

// ---------- atajos ----------
document.addEventListener('keydown', (e) => {
  if (e.defaultPrevented || e.isComposing || e.keyCode === 229) return
  if (e.key === 'Escape') {
    const d = e.target.closest?.(MENUS) || $(MENUS)
    if (d) {
      d.open = false
      $('summary', d).focus()
    }
    return
  }
  if (e.metaKey || e.ctrlKey || e.altKey || enCampo(e.target) || !leeAtajos()) return
  if (e.key === '?') return abreAyuda()
  if (e.repeat) return
  if (e.key === 't' && $('[data-island=paleta]')?.dataset.proyecto) {
    e.preventDefault() // sin esto la «t» se escribe en el cuadro que se abre
    abrePaleta('archivos')
  } else if (e.key === 'e') {
    const editar = $('[data-atajo="e"]')
    if (editar) (e.preventDefault(), editar.click())
  }
})

// ---------- página de error que se recupera sola: data-recargar="segundos" ----------
let recarga
const programaRecarga = () => {
  clearTimeout(recarga)
  const el = $('[data-recargar]')
  if (el) recarga = setTimeout(() => (document.hidden ? programaRecarga() : el.isConnected && location.reload()), el.dataset.recargar * 1000)
}

// ---------- htmx: foco, desplazamiento, errores y sondeo ----------
let rutaPrevia = location.pathname
document.addEventListener('htmx:afterSettle', (e) => {
  // Solo una navegación cierra los menús: los fragmentos (la lista del selector, las cifras en vivo) no.
  if (location.pathname !== rutaPrevia) cierraMenus()
  ajustaTiras()
  pintaTema()
  pintaAtajos()
  marcaDesplazables()
  programaRecarga()
  const secreto = muestraSecreto(document) // manda sobre el principio de la página
  if (location.pathname !== rutaPrevia) {
    rutaPrevia = location.pathname
    const c = $('#contenido')
    if (c && !secreto) {
      c.scrollTop = 0
      c.focus({ preventScroll: true })
    }
  }
  montaIslas()
  limpiaIslas()
})
// Después del anterior, que al cambiar de ruta lleva el foco a #contenido.
document.addEventListener('htmx:afterSettle', (e) => errorTrasEnvio(e, document))
// Los sondeos marcados con data-pausa-oculta se detienen mientras la pestaña está en segundo plano, hay un menú de «Posponer»
// abierto o una respuesta a medias (data-responder, como en islands/vivo-sse.js).
document.addEventListener('htmx:beforeRequest', (e) => {
  const ocupado = '[data-posponer][open], [data-responder]:focus-within, [data-responder] textarea:not(:placeholder-shown), [data-responder] input:checked'
  if ((document.hidden || document.querySelector(ocupado)) && e.target.closest?.('[data-pausa-oculta]')) e.preventDefault()
})

// ---------- islas: carga bajo demanda de JS y CSS ----------
// El servidor deja <meta name="jighub-islas" content='…'> con {nombre: {js, css}} (URLs con hash).
// Cada <div data-island="nombre"> se monta una vez; la isla exporta montar(el) y desmontar(el).
const montadas = new Map()
const cargas = new Map()
const mapaIslas = () => {
  try { return JSON.parse(($('meta[name=jighub-islas]') || {}).content || '{}') } catch { return {} }
}
const hoja = (href) =>
  new Promise((ok) => {
    if ($$('link[rel=stylesheet]').some((l) => l.getAttribute('href') === href)) return ok()
    const l = document.createElement('link')
    l.rel = 'stylesheet'
    l.href = href
    l.onload = l.onerror = () => ok()
    document.head.append(l)
  })
const cargaIsla = (nombre) => {
  if (!cargas.has(nombre)) {
    const def = mapaIslas()[nombre]
    if (!def) return Promise.reject(new Error('isla desconocida: ' + nombre))
    const p = Promise.all([def.css ? hoja(def.css) : null, import(def.js), estilosListos]).then(([, m]) => m)
    p.catch(() => cargas.delete(nombre))
    cargas.set(nombre, p)
  }
  return cargas.get(nombre)
}
function montaIslas() {
  for (const el of $$('[data-island]:not([data-montada]):not([data-perezosa])')) {
    el.dataset.montada = '1'
    cargaIsla(el.dataset.island).then(
      (m) => {
        if (!el.isConnected) return
        if (montadas.has(el)) m.desmontar(el) // el morph repintó una isla sin fuente: se monta de nuevo sobre lo nuevo
        montadas.set(el, m)
        m.montar(el)
      },
      () => {
        el.textContent = tx('This view could not be loaded. Reload the page.', 'No se pudo cargar esta vista. Recarga la página.')
        delete el.dataset.montada
      },
    )
  }
}
function limpiaIslas() {
  for (const [el, m] of montadas) if (!el.isConnected) (m.desmontar(el), montadas.delete(el))
}

// ---------- guiones de una sola clase de página (ninguna es la del diff): se descargan donde hacen falta ----------
const porPagina = [
  ['precarga', 'a'], ['passkeys', 'form[data-passkey]'], ['issues', '[data-issues], [data-issue]'], ['codigo', '#vista-codigo, .codigo'], ['mirar', '[data-bandeja]'],
  ['citar', '[data-citar]'], ['busqueda', '[data-busqueda]'], ['telefono', '[data-telefono]'], ['adjuntar', '[data-imagenes]'], ['lineas', '.prosa a[href*="/archivo/"][href*="#L"]'], ['tramos', '.tramo'], ['cabecera-fija', '.codigo[data-ambitos]'], ['zoom', '.zoom'],
]
let conPasskeys = false
const cargaPorPagina = () =>
  porPagina.forEach(([n, s]) => $(s) && cargaIsla(n).then(() => n === 'passkeys' && (conPasskeys = true), () => {}))
document.addEventListener('htmx:afterSettle', cargaPorPagina)
// enviar el formulario antes de que llegue su guion lo mandaría como uno corriente
document.addEventListener(
  'submit',
  (e) => {
    const f = e.target
    if (conPasskeys || !f.matches('form[data-passkey]')) return
    e.preventDefault()
    cargaIsla('passkeys').then(() => ((conPasskeys = true), f.requestSubmit()), () => {})
  },
  true,
)

// Las respuestas guardadas se piden al acercarse a un cuadro que las ofrece (ratón o foco), antes de abrir el selector.
const acercaRespuestas = (e) => e.target.closest?.('form')?.querySelector('[data-resp]') && cargaIsla('respuestas').catch(() => {})
document.addEventListener('focusin', acercaRespuestas)
document.addEventListener('pointerover', acercaRespuestas)

// Las sugerencias de @ y # se descargan al entrar en un cuadro de texto; el guion decide en cuáles actúa.
document.addEventListener('focusin', (e) => e.target.tagName === 'TEXTAREA' && cargaIsla('autocompletar').catch(() => {}))
// Igual los atajos de markdown (negrita, enlaces, listas).
document.addEventListener('focusin', (e) => e.target.tagName === 'TEXTAREA' && cargaIsla('escribir').catch(() => {}))

// ---------- diagramas mermaid: el gestor se descarga solo si la página tiene uno ----------
// Un observador cubre todo lo que trae HTML después (htmx, la vista previa del editor, los comentarios del diff).
const diagramas = document.getElementsByClassName('diagrama')
const miraDiagramas = () => diagramas.length && cargaIsla('diagrama').then((m) => m.dibuja(), () => {})

// Lo mismo con las citas de código: un comentario del diff se pinta después de que porPagina ya haya mirado. Cargado el guion,
// se vigila solo.
const prosas = document.getElementsByClassName('prosa')
let conCitas = false
const miraCitas = () => {
  if (conCitas || !prosas.length || !$('.prosa a[href*="/archivo/"][href*="#L"]')) return
  conCitas = true
  cargaIsla('lineas').catch(() => (conCitas = false))
}

// ---------- paleta ⌘K: se descarga en un rato libre (así ⌘K no espera ni pierde teclas) y se monta al pedirla ----------
addEventListener('load', () => setTimeout(() => $('[data-island=paleta]') && cargaIsla('paleta').catch(() => {}), 500))
const abrePaleta = (solo = '') => {
  const el = $('[data-island=paleta]')
  if (!el) return false
  el.dataset.solo = solo // si la isla aún no está montada, lo lee al montarse
  if (el.dataset.montada) {
    el.dispatchEvent(new CustomEvent('jighub:paleta', { detail: { solo } }))
    return true
  }
  el.dataset.abrir = '1'
  el.removeAttribute('data-perezosa')
  montaIslas()
  return true
}
document.addEventListener('keydown', (e) => {
  if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k' && !e.defaultPrevented) {
    const el = $('[data-island=paleta]')
    // ya montada: la propia isla atiende el atajo; si no, lo atiende el shell al cargarla
    if (el && !el.dataset.montada) {
      e.preventDefault()
      abrePaleta()
    }
  }
})
document.addEventListener('click', (e) => {
  if (!e.target.closest) return
  if (e.target.closest('[data-paleta]')) abrePaleta()
  else if (e.target.closest('[data-ir-archivo]')) abrePaleta('archivos')
})

// Lo visitado (proyectos, archivos, cambios, issues y personas) se anota en el navegador, por cuenta: la paleta lo sube en los
// resultados y lo ofrece como «Recientes» si el servidor confirma que todavía se puede ver (`b`).
function anotaVisita() {
  const el = $('[data-island=paleta]')
  if (!el || $('main .vacio-error')) return
  const ruta = location.pathname
  const base = el.dataset.proyecto || ''
  const titulo = () => ($('main h1') ? $('main h1').textContent.trim().replace(/\s+/g, ' ') : '')
  let m
  let it
  if ((m = ruta.match(/^\/u\/([^/]+)$/))) it = { t: m[1], s: tx('Person', 'Persona'), i: 'users', b: ruta }
  else if (base && ruta.startsWith(base + '/')) {
    const resto = ruta.slice(base.length)
    const proy = base.slice(1)
    if (resto === '/') it = { t: proy.split('/')[1], s: proy.split('/')[0], i: 'folders' }
    else if ((m = resto.match(/^\/archivo\/(?:@\d+\/)?(.+)$/))) it = { t: decodeURIComponent(m[1]), s: proy, i: 'file', m: true }
    else if ((m = resto.match(/^\/cambio\/(\d+)$/))) it = { t: '@' + m[1], s: `${proy} · ${titulo()}`, i: 'tronco', m: true }
    else if ((m = resto.match(/^\/issues\/(\d+)$/))) it = { t: '#' + m[1], s: `${proy} · ${titulo()}`, i: 'circle-dot', m: true }
    if (it) it.b = base
  }
  if (!it) return
  it.h = ruta
  const clave = `jighub:recientes:${el.dataset.usuario || ''}`
  try {
    const antes = JSON.parse(localStorage.getItem(clave) || '[]')
    localStorage.setItem(clave, JSON.stringify([it, ...antes.filter((x) => x.h !== ruta)].slice(0, 30)))
  } catch {
    /* sin almacenamiento, la paleta va sin recientes */
  }
}
document.addEventListener('htmx:afterSettle', anotaVisita)

// ---------- enviar con ⌘/Ctrl + Intro desde un campo de texto marcado con data-enviar-con-cmd ----------
document.addEventListener('keydown', (e) => {
  if (e.key !== 'Enter' || !(e.metaKey || e.ctrlKey) || e.isComposing) return
  const t = e.target
  if (!(t instanceof HTMLTextAreaElement) || !t.hasAttribute('data-enviar-con-cmd') || !t.form) return
  e.preventDefault()
  t.form.requestSubmit()
})

// ---------- zonas con desplazamiento horizontal: alcanzables con el teclado (WCAG 2.1.1) ----------
// Una tabla o un bloque de código más ancho que su caja solo se puede mover con el ratón salvo que reciba el foco.
// Si desborda (a lo ancho o a lo alto) y no tiene dentro nada enfocable, recibe tabindex=0 y, para que el lector sepa qué es,
// role=region y un nombre (aria-label) cuando la plantilla no los puso.
const DESPLAZABLES = '.tabla-envoltura, .formula, .prosa pre, .prosa table, .ctx-cod, .res-pre, .ref-caja, .ref-bloque, .entrega-detalle pre, .sugerencia-diff, .contrib-guia-cuerpo, .hook-eventos, .opciones-lista, .incidente-resumen, .tablero-estatico'
const nombreDesplazable = (el) => {
  const cap = el.querySelector('caption')
  if (cap && cap.textContent.trim()) return tx('Table: ', 'Tabla: ') + cap.textContent.trim()
  if (el.matches('pre') || el.querySelector('pre, code')) return tx('Scrollable code block', 'Bloque de código desplazable')
  if (el.matches('table') || el.querySelector('table')) return tx('Scrollable table', 'Tabla desplazable')
  return tx('Scrollable area', 'Zona desplazable')
}
const marcaDesplazables = () => {
  for (const el of $$(DESPLAZABLES)) {
    if (el.hasAttribute('tabindex') || (el.scrollWidth <= el.clientWidth && el.scrollHeight <= el.clientHeight) || $('a[href], button, input, select, textarea, summary', el)) continue
    el.tabIndex = 0
    if (!el.hasAttribute('role') && !el.hasAttribute('aria-label') && !el.hasAttribute('aria-labelledby') && !el.matches('table')) {
      el.setAttribute('role', 'region')
      el.setAttribute('aria-label', nombreDesplazable(el))
    }
  }
}

// Los id de un README llevan «u-» (para que no imiten anclas de jighub): un enlace a `#titulo` sigue llegando a su sitio.
const anclaDeUsuario = () => anclaDeHash(location.hash, document)?.scrollIntoView()
addEventListener('hashchange', anclaDeUsuario)
addEventListener('DOMContentLoaded', anclaDeUsuario)
// Al navegar con boost no hay ninguno de los dos, y htmx busca el id sin «u-».
document.addEventListener('htmx:afterSettle', (e) => e.detail.boosted && anclaDeUsuario())

// Cada título de un README o de la wiki lleva al lado un enlace a su sección, como en GitHub. Solo los que pintó jighub desde
// un documento («u-»); se pone aquí para que el texto del encabezado siga siendo el del documento en el HTML servido.
const anclasDeSeccion = () => {
  for (const h of $$('.prosa :is(h1, h2, h3, h4, h5, h6)[id^="u-"]')) {
    if (h.querySelector(':scope > .md-ancla')) continue
    const a = document.createElement('a')
    a.className = 'md-ancla'
    a.href = '#' + h.id
    a.textContent = '#'
    a.setAttribute('aria-label', tx('Link to section ', 'Enlace a la sección ') + h.textContent.trim())
    h.append(a)
  }
}
// Con la hoja entera puesta: antes, la marca saldría un momento sin su estilo (estilos.js).
addEventListener('htmx:load', () => estilosListos.then(anclasDeSeccion))

// Una conversación larga llega por tramos, igual que las revisiones de un cambio: un enlace a un comentario o a una revisión
// que no vino en la página pide el suyo (`?comentario=`, `?revision=`).
const anclaDeComentario = () => {
  const m = /^#(c|rev)-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$/.exec(location.hash)
  if (!m) return
  const [, tipo, id] = m
  const [lista, param, otros] = tipo === 'c' ? ['conversacion', 'comentario', ['tras', 'hilo', 'desde']] : ['revision', 'revision', ['rtras']]
  if (document.getElementById(`${tipo}-${id}`) || !document.getElementById(lista)) return
  const u = new URL(location.href)
  if (u.searchParams.get(param) === id) return
  for (const p of otros) u.searchParams.delete(p)
  u.searchParams.set(param, id)
  location.replace(u)
}
addEventListener('hashchange', anclaDeComentario)
addEventListener('DOMContentLoaded', anclaDeComentario)
document.addEventListener('htmx:afterSettle', anclaDeComentario)

// ---------- avisos del dispositivo: atarlos otra vez al volver a entrar ----------
const miraReatar = () => {
  try {
    if (tocaReatar($('[data-island=paleta]')?.dataset.usuario || '', localStorage, sessionStorage)) cargaIsla('reata').then((m) => m.mira(), () => {})
  } catch {
    /* sin almacenamiento no hay nada que reatar */
  }
}
document.addEventListener('htmx:afterSettle', miraReatar) // entrar puede no recargar la página

// ---------- arranque ----------
const arranque = () => {
  pintaTema()
  pintaAtajos()
  marcaDesplazables()
  ajustaTiras()
  programaRecarga()
  montaIslas()
  anotaVisita()
  cargaPorPagina()
  miraReatar()
  enfocaError(document) // un envío sin boost recarga la página con sus errores
  new MutationObserver(() => (miraDiagramas(), miraCitas())).observe(H, { childList: true, subtree: true })
  miraDiagramas()
}
if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', arranque)
else arranque()

// Una página cargada entera con un secreto recién creado.
muestraSecreto(document)
