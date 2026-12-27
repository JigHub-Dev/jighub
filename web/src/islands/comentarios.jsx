// Comentarios por línea dentro de la isla del diff. El servidor entrega los hilos ya con el markdown convertido a HTML seguro
// (internal/md); aquí solo se colocan, se escriben respuestas y se reacciona. Todo cambio vuelve del servidor como el hilo entero.
import { useState, useEffect, useRef, useCallback } from 'preact/hooks'
import { cambiaSugerencia } from '../js/visto.js'
import { bloqueSugerencia } from '../js/rango.js'
import { pregunta } from '../js/pregunta.js'
import { tx, txn } from '../js/idioma.js'

const I = ({ n, iconos }) => (
  <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#${n}`} /></svg>
)

// Misma regla que el servidor (ui.claseAvatar): ocho tonos estables por hash FNV-1a del nombre.
function claseAvatar(nombre) {
  let h = 0x811c9dc5
  for (const b of new TextEncoder().encode(nombre.toLowerCase())) {
    h ^= b
    h = Math.imul(h, 0x01000193) >>> 0
  }
  return 'av-' + (h % 8)
}
function iniciales(nombre) {
  const p = nombre.split(/[^\p{L}\p{N}]+/u).filter(Boolean)
  if (!p.length) return '?'
  return (p.length === 1 ? [...p[0]].slice(0, 2).join('') : [...p[0]][0] + [...p[1]][0]).toUpperCase()
}

export async function envia(url, datos) {
  let r
  try {
    r = await fetch(url, {
      method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify(datos),
    })
  } catch {
    throw new Error(tx('The server didn’t respond. Check your connection and try again.', 'No hubo respuesta del servidor. Revisa tu conexión y reintenta.'))
  }
  const j = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(j.error || (r.status === 401 ? tx('Your session expired. Sign in again.', 'Tu sesión expiró. Entra de nuevo.') : tx('Couldn’t save. Try again.', 'No se pudo guardar. Reintenta.')))
  return j
}

// El servidor entrega los hilos por tandas, de los más nuevos a los más antiguos (`next`): se piden una tras otra, hasta
// PAGINAS. d es la primera respuesta; faltan dice que quedaron hilos antiguos sin traer.
const PAGINAS = 20
async function pideTodos(url, signal) {
  let d = null
  let hilos = []
  let antes = ''
  for (let i = 0; i < PAGINAS; i++) {
    const r = await fetch(antes ? `${url}?antes=${antes}` : url, { credentials: 'same-origin', headers: { Accept: 'application/json' }, signal })
    if (!r.ok) throw r.status
    const j = await r.json()
    d ||= j
    hilos = [...(j.threads || []), ...hilos]
    antes = j.next || ''
    if (!antes) break
  }
  return { d, hilos, faltan: !!antes }
}

// Carga los hilos del cambio. Devuelve [estado, ponHilo, recarga]: ponHilo(h) reemplaza o añade un hilo; un hilo con `gone` desaparece.
// batch: este cambio admite revisión por lotes; puedeRevisar: quien mira puede dejar «revisado» o «con reparos» al enviarla;
// propio: el cambio es en parte suyo y solo puede dejar reparos.
export function useComentarios(base, numero) {
  const [st, setSt] = useState({ hilos: [], puede: false, logueado: false, emojis: [], listo: false })
  const carga = useRef(() => {})
  useEffect(() => {
    if (!base || !numero) return
    let ac = null
    const pide = (carga.current = () => {
      if (ac) ac.abort()
      ac = new AbortController()
      pideTodos(`${base}/cambio/${numero}/comentarios.json`, ac.signal)
        .then(({ d, hilos, faltan }) => setSt({ hilos, faltan, conversacion: d.conversation, puede: !!d.canComment, logueado: !!d.loggedIn, emojis: d.emojis || [], batch: !!d.batch, puedeRevisar: !!d.canReview, propio: !!d.ownChange, listo: true }))
        .catch((e) => {
          if (e && e.name === 'AbortError') return
          setSt((p) => ({ ...p, fallo: e === 401 ? tx('Your session expired. Sign in again to read and comment.', 'Tu sesión venció. Entra de nuevo para ver y comentar.') : tx('We couldn’t load the comments on this change.', 'No pudimos cargar los comentarios de este cambio.') }))
        })
    })
    pide()
    // vivo.js avisa cuando cambia la conversación de este cambio (o se reconectó): se vuelven a pedir los hilos.
    const vivo = (e) => {
      const t = e.detail && e.detail.tipo
      if (t === 'conversacion' || t === 'reconexion') pide()
    }
    window.addEventListener('jighub:vivo', vivo)
    return () => {
      window.removeEventListener('jighub:vivo', vivo)
      if (ac) ac.abort()
    }
  }, [base, numero])
  const pon = useCallback((h) => {
    setSt((p) => {
      if (h && h.gone) return { ...p, hilos: p.hilos.filter((x) => x.id !== h.gone) }
      if (!h || !h.id) return p
      const i = p.hilos.findIndex((x) => x.id === h.id)
      const hilos = i < 0 ? [...p.hilos, h] : p.hilos.map((x, k) => (k === i ? h : x))
      return { ...p, hilos }
    })
  }, [])
  const recarga = useCallback(() => carga.current(), [])
  return [st, pon, recarga]
}

// Al cerrarse un formulario o un panel, el foco vuelve al botón que lo abrió (si no, cae al <body>). Devuelve el ref de ese botón.
function useVuelveFoco(abierto) {
  const ref = useRef(null)
  const antes = useRef(abierto)
  useEffect(() => {
    if (antes.current && !abierto) ref.current?.focus({ preventScroll: true })
    antes.current = abierto
  }, [abierto])
  return ref
}

// Cada caja necesita su id: puede haber varias abiertas a la vez, y useId se repite entre islas montadas por separado.
let cajas = 0

// El diff solo pinta las filas a la vista: al desplazarse, la caja en la que se escribe se desmonta. Lo escrito se guarda aquí
// hasta que se envía o se cancela, y la respuesta o la edición a medias vuelven abiertas. Los hilos nuevos y las respuestas
// sobreviven además a recargar (localStorage, por cuenta, siete días). Las ediciones no: reponer una vieja pisaría lo que
// entró después. El prefijo es el de envio.js, así que cerrar la sesión también los borra.
const desdes = new Map() // la primera línea de un hilo nuevo sobre varias
const seGuarda = (k) => k.startsWith('n:') || k.startsWith('r:')
const prefijo = () => {
  const usuario = document.querySelector('[data-island=paleta]')?.dataset.usuario
  return usuario ? `jighub:borrador:diff:${usuario}:` : null
}
function apunta(k, v) {
  const p = seGuarda(k) && prefijo()
  if (!p) return
  try {
    if (v?.trim()) localStorage.setItem(p + k, JSON.stringify({ v, desde: desdes.get(k), hasta: Date.now() + 7 * 864e5 }))
    else localStorage.removeItem(p + k)
  } catch {}
}
class Guardados extends Map {
  set(k, v) {
    super.set(k, v)
    apunta(k, v)
    return this
  }
  delete(k) {
    desdes.delete(k)
    apunta(k)
    return super.delete(k)
  }
}
const borradores = new Guardados()
function recupera() {
  const p = prefijo()
  if (!p) return
  try {
    for (const k of Object.keys(localStorage)) {
      if (!k.startsWith(p)) continue
      const d = JSON.parse(localStorage.getItem(k))
      if (!d || d.hasta < Date.now()) {
        localStorage.removeItem(k)
        continue
      }
      Map.prototype.set.call(borradores, k.slice(p.length), d.v)
      if (d.desde) desdes.set(k.slice(p.length), d.desde)
    }
  } catch {}
}
recupera()
// Los bloques de sugerencia que puso el botón: mientras nadie los toque, siguen al rango.
const sugeridos = new Map()
const claveNuevo = (base, numero, path, clave) => `n:${base}:${numero}:${path}:${clave}`

// La caja de un hilo nuevo que quedó a medias en este archivo, para volver a abrirla.
export function aMedias(base, numero, path) {
  const p = claveNuevo(base, numero, path, '')
  for (const k of borradores.keys()) {
    const clave = k.slice(p.length)
    if (k.startsWith(p) && /^[on]\d+$/.test(clave) && borradores.get(k).trim()) return { clave, desde: desdes.get(k) || +clave.slice(1) }
  }
  return null
}

// Lo escrito en un hilo nuevo pasa de la fila `de` a la fila `a` cuando cambia la última línea del rango.
export function mudaBorrador(base, numero, path, de, a) {
  const viejo = claveNuevo(base, numero, path, de), nuevo = claveNuevo(base, numero, path, a)
  if (!borradores.has(viejo) || borradores.has(nuevo)) return // si allí ya había algo escrito, se quedan los dos
  borradores.set(nuevo, borradores.get(viejo))
  borradores.delete(viejo)
  if (sugeridos.has(viejo)) sugeridos.set(nuevo, sugeridos.get(viejo))
  sugeridos.delete(viejo)
}

function Campo({ valor, setValor, placeholder, etiqueta, enviar, cancelar, foco, quieto }) {
  const ref = useRef(null)
  const [id] = useState(() => `cm-caja-${++cajas}`)
  useEffect(() => {
    // La que vuelve al pintarse su fila no mueve el desplazamiento.
    const t = ref.current
    if (!foco || !t) return
    t.focus({ preventScroll: quieto })
    t.setSelectionRange(t.value.length, t.value.length) // con texto ya puesto (borrador o cita), se sigue al final
  }, [])
  return (
    <>
      <label class="sr" for={id}>{etiqueta}</label>
      <textarea id={id} ref={ref} class="entrada" rows={3} value={valor} placeholder={placeholder} maxLength={40000}
        onInput={(e) => setValor(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) (e.preventDefault(), enviar())
          else if (e.key === 'Escape' && cancelar && !(e.isComposing || e.keyCode === 229)) (e.stopPropagation(), cancelar())
        }} />
    </>
  )
}

// La vista previa la pinta el servidor con las mismas reglas que al publicar (el mismo HTML que traen los comentarios).
function VistaPrevia({ texto }) {
  const [html, setHtml] = useState(null)
  useEffect(() => {
    const corta = new AbortController()
    const proyecto = location.pathname.split('/').slice(0, 3).join('/')
    fetch(`${proyecto}/vista-previa`, { method: 'POST', credentials: 'same-origin', body: new URLSearchParams({ body: texto }), signal: corta.signal })
      .then((r) => (r.ok && !r.redirected ? r.text() : Promise.reject(new Error())))
      .then(setHtml, () => corta.signal.aborted || setHtml(`<p>${tx('The preview couldn’t be prepared.', 'No se pudo preparar la vista previa.')}</p>`))
    return () => corta.abort()
  }, [texto])
  if (html === null) return <p class="mut" role="status">{tx('Preparing the preview…', 'Preparando la vista previa…')}</p>
  return <div class="vista-previa prosa" hx-disable="" aria-live="polite" dangerouslySetInnerHTML={{ __html: html }} />
}

// Las respuestas guardadas y las plantillas del proyecto, como en los cuadros de la conversación. El servidor las entrega con
// las variables ya puestas; se piden la primera vez que se abre.
function Plantillas({ insertar }) {
  const [lista, setLista] = useState(null)
  const [fallo, setFallo] = useState(false) // no es lo mismo que no tener ninguna: se dice y se deja reintentar
  const pide = async () => {
    setFallo(false)
    const [, org, proyecto, , n] = location.pathname.split('/')
    const q = new URLSearchParams({ en: `${org}/${proyecto}` })
    if (/^\d+$/.test(n || '')) q.set('n', n)
    try {
      const r = await fetch(`/ajustes/respuestas/selector?${q}`, { credentials: 'same-origin', headers: { Accept: 'application/json' } })
      if (!r.ok) throw new Error()
      setLista((await r.json()).replies)
    } catch {
      setFallo(true)
    }
  }
  return (
    <details class="resp" onToggle={(e) => e.currentTarget.open && !lista && pide()} onKeyDown={(e) => { if (e.key === 'Escape' && e.currentTarget.open) (e.preventDefault(), e.stopPropagation(), (e.currentTarget.open = false)) }}>
      <summary class="btn btn-fantasma btn-pequeno">{tx('Saved replies', 'Respuestas guardadas')}</summary>
      <div class="resp-panel" role="group" aria-label={tx('Saved replies', 'Respuestas guardadas')} aria-live="polite">
        {lista === null && !fallo && <p class="resp-vacio">{tx('Loading…', 'Cargando…')}</p>}
        {fallo && <p class="resp-vacio">{tx('The replies couldn’t be loaded.', 'No se pudieron cargar las respuestas.')} <button type="button" class="btn btn-pequeno" onClick={pide}>{tx('Try again', 'Reintentar')}</button></p>}
        {lista && !lista.length && <p class="resp-vacio">{tx('There are no saved replies or templates.', 'No hay respuestas guardadas ni plantillas.')}</p>}
        <ul class="resp-lista" role="list">
          {(lista || []).map((x) => (
            <li>
              <button type="button" class="resp-item" onClick={(e) => { e.currentTarget.closest('details').open = false; insertar(x.text) }}>
                <b>{x.title}</b>
                <small>{x.group}</small>
              </button>
            </li>
          ))}
        </ul>
      </div>
    </details>
  )
}

// Un formulario de una caja de texto con Enviar y Cancelar. accion(texto) devuelve una promesa.
// extra = { boton, accion }: un segundo botón (secundario) que usa su propia acción, como «Empezar revisión».
// La revisión sobre la que se empezó cada edición: lo que llegue en vivo mientras se escribe no la mueve.
const bases = new Map()

function Formulario({ borrador, inicial = '', rev, placeholder, etiqueta, boton, accion, cierra, foco = true, extra }) {
  const [base] = useState(() => {
    if (!bases.has(borrador)) bases.set(borrador, rev)
    return bases.get(borrador)
  })
  const [vuelve] = useState(() => borradores.has(borrador))
  const [t, setT] = useState(() => borradores.get(borrador) ?? inicial)
  const escribe = (v) => {
    borradores.set(borrador, v)
    setT(v)
  }
  const cancela = () => {
    borradores.delete(borrador)
    bases.delete(borrador)
    cierra()
  }
  const [ocupado, setOcupado] = useState(false)
  const [err, setErr] = useState('')
  const [previa, setPrevia] = useState(null) // el texto que se está mirando pintado
  const enviar = async (acc = accion) => {
    if (ocupado) return
    if (!t.trim()) return setErr(tx('Write something before sending.', 'Escribe algo antes de enviar.'))
    setOcupado(true)
    setErr('')
    try {
      await acc(t, base)
      cancela()
    } catch (e) {
      setErr(e.message)
      setOcupado(false)
    }
  }
  return (
    <div class="cm-form">
      <Campo valor={t} setValor={escribe} placeholder={placeholder} etiqueta={etiqueta} enviar={() => enviar()} cancelar={cancela} foco={foco} quieto={vuelve} />
      {err && <p class="campo-error" role="alert">{err}</p>}
      {previa !== null && <VistaPrevia texto={previa} />}
      <div class="form-acciones">
        <button type="button" class="btn btn-primario btn-pequeno" disabled={ocupado} onClick={() => enviar()}>{boton}</button>
        {extra && <button type="button" class="btn btn-pequeno" disabled={ocupado} onClick={() => enviar(extra.accion)}>{extra.boton}</button>}
        <Plantillas insertar={(x) => escribe(t ? `${t.replace(/\n+$/, '')}\n${x}` : x)} />
        <button type="button" class="btn btn-fantasma btn-pequeno" aria-pressed={previa !== null} disabled={!t.trim()} onClick={() => setPrevia(previa === null ? t : null)}>{tx('Preview', 'Vista previa')}</button>
        <button type="button" class="btn btn-fantasma btn-pequeno" onClick={cancela}>{tx('Cancel', 'Cancelar')}</button>
        <span class="mut composer-ayuda"><kbd>⌘</kbd> <kbd>↵</kbd> {tx('sends', 'envía')} · <kbd>Esc</kbd> {tx('cancels', 'cancela')}</span>
      </div>
    </div>
  )
}

function Reacciones({ c, com, base }) {
  const [abre, setAbre] = useState(false)
  const botonAbre = useVuelveFoco(abre)
  const reacciona = async (key) => {
    setAbre(false)
    try {
      com.pon(await envia(`${base}/comentarios/${c.id}/reaccion`, { emoji: key }))
    } catch (e) {
      com.avisa(e.message)
    }
  }
  const rs = c.reactions || []
  if (!rs.length && !com.puede) return null
  return (
    <div class="reacciones">
      {rs.map((r) => (
        <button type="button" class="reac" aria-pressed={r.mine} disabled={!com.puede} title={`${r.label}: ${r.who}`} onClick={() => reacciona(r.key)}>
          <span aria-hidden="true">{r.glyph}</span><span>{r.count}</span><span class="sr">{r.label}</span>
        </button>
      ))}
      {com.puede && (
        <span class="reac-mas" data-abierto={abre} onKeyDown={(e) => { if (e.key === 'Escape' && abre) (e.preventDefault(), e.stopPropagation(), setAbre(false)) }}>
          <button ref={botonAbre} type="button" class="reac" aria-label={tx('Add a reaction', 'Añadir una reacción')} aria-expanded={abre} onClick={() => setAbre(!abre)}><I n="smile-plus" iconos={com.iconos} /></button>
          {abre && (
            <div class="reac-lista" role="group" aria-label={tx('Reactions', 'Reacciones')}>
              {com.emojis.map((e) => (
                <button type="button" class="reac" title={e.label} onClick={() => reacciona(e.key)}><span aria-hidden="true">{e.glyph}</span><span class="sr">{e.label}</span></button>
              ))}
            </div>
          )}
        </span>
      )}
    </div>
  )
}

// Lo seleccionado dentro del texto de un comentario («» si nada).
function seleccionEn(art) {
  const s = getSelection()
  if (!s || s.isCollapsed || !s.rangeCount) return ''
  const n = s.getRangeAt(0).commonAncestorContainer
  const el = n.nodeType === 1 ? n : n.parentElement
  if (!art?.querySelector('.prosa')?.contains(el)) return ''
  return s.toString().replace(/^\n+|\s+$/g, '')
}

// MenuComentario es el de la conversación (commentMenu, conversation.templ): copiar el enlace, citar en la respuesta y
// abrir un issue con la cita. «Copiar enlace» lo atiende shell.js.
function MenuComentario({ c, com, onCita }) {
  const guardada = useRef('') // abrir el menú con el ratón deshace la selección
  const proyecto = location.pathname.split('/').slice(0, 3).join('/')
  const cita = async (e) => {
    const menu = e.currentTarget.closest('details')
    const elegido = seleccionEn(menu.closest('article')) || guardada.current
    guardada.current = ''
    menu.open = false
    if (elegido) return onCita(elegido.split('\n').map((l) => (l ? '> ' + l : '>')).join('\n') + '\n')
    try {
      const r = await fetch(`${proyecto}/comentarios/${c.id}/cita`, { credentials: 'same-origin' })
      if (!r.ok || !r.headers.get('content-type')?.startsWith('text/plain')) throw new Error()
      onCita(await r.text())
    } catch {
      com.avisa(tx('Couldn’t quote: reload the page.', 'No se pudo citar: recarga la página.'))
    }
  }
  return (
    <details class="menu-mas com-menu">
      <summary class="boton-icono" aria-label={tx(`More actions for ${c.author}’s comment`, `Más acciones del comentario de ${c.author}`)} onPointerDown={(e) => (guardada.current = seleccionEn(e.currentTarget.closest('article')))}>
        <I n="ellipsis" iconos={com.iconos} />
      </summary>
      <div class="menu-mas-cuerpo">
        <button type="button" class="btn btn-fantasma btn-pequeno" data-copiar={`${com.conversacion}?comentario=${c.id}#c-${c.id}`}><I n="link" iconos={com.iconos} /><span>{tx('Copy link', 'Copiar enlace')}</span></button>
        {onCita && !c.hidden && <button type="button" class="btn btn-fantasma btn-pequeno" onClick={cita}><I n="corner-down-right" iconos={com.iconos} /><span>{tx('Quote in reply', 'Citar en la respuesta')}</span></button>}
        {com.puede && !c.hidden && <a class="btn btn-fantasma btn-pequeno" hx-boost="false" href={`${proyecto}/issues/nuevo?desde=${c.id}`}><I n="circle-dot" iconos={com.iconos} /><span>{tx('Open an issue with the quote', 'Abrir un issue con la cita')}</span></a>}
      </div>
    </details>
  )
}

function Comentario({ c, com, base, hilo, onCita }) {
  const [edita, setEdita] = useState(() => borradores.has('e:' + c.id))
  const botonEdita = useVuelveFoco(edita)
  // Una sugerencia que cambió no se repinta bajo quien la lee: sigue la de antes (el servidor la rechaza) hasta «Actualizar».
  const visto = useRef(c.html)
  const [, repinta] = useState(0)
  const cambio = cambiaSugerencia(visto.current, c.html)
  if (!cambio) visto.current = c.html
  const borra = async () => {
    // Mismos textos que deleteCommentConfirm (conversation.templ).
    const aviso = c.pending
      ? tx('Delete this pending comment? It’s removed and doesn’t stay in the history; nobody else has seen it.', '¿Borrar este comentario pendiente? Se elimina y no queda en el historial; nadie más lo ha visto.')
      : c.hidden
        ? tx('Delete this comment? It stops showing. Because it’s hidden, only the project’s moderators can read it in the history. Emails and notifications already sent can’t be taken back.', '¿Borrar este comentario? Deja de verse. Como está oculto, solo quienes moderan el proyecto pueden leerlo en el historial. Los correos o avisos que ya salieron no se pueden retirar.')
        : c.mine
          ? tx('Delete this comment? It stops showing. You and the project’s moderators can still read it in the history. Emails and notifications already sent can’t be taken back.', '¿Borrar este comentario? Deja de verse. Tú y quienes moderan el proyecto aún podéis leerlo en el historial. Los correos o avisos que ya salieron no se pueden retirar.')
          : tx('Delete this comment? It stops showing. Its author and the project’s moderators can still read it in the history. Emails and notifications already sent can’t be taken back.', '¿Borrar este comentario? Deja de verse. Quien lo escribió y quienes moderan el proyecto aún pueden leerlo en el historial. Los correos o avisos que ya salieron no se pueden retirar.')
    if (!(await pregunta(aviso, { aceptar: tx('Delete', 'Borrar'), peligro: true }))) return
    const region = document.getElementById('c-' + c.id)?.closest('.dv-scroll')
    try {
      com.pon(await envia(`${base}/comentarios/${c.id}/borrar`, {}))
      // El botón «Borrar» ya no está: el foco queda en el comentario borrado o, si desapareció, en las líneas.
      requestAnimationFrame(() => (document.getElementById('c-' + c.id) || region)?.focus({ preventScroll: true }))
    } catch (e) {
      com.avisa(e.message)
    }
  }
  return (
    <article class="com" id={'c-' + c.id} tabindex={-1}>
      <header class="com-cab">
        <span class={'avatar ' + (c.agent ? 'avatar-agente ' : '') + claseAvatar(c.author)} title={c.author}>{c.photo ? <img class="avatar-foto" src={c.photo} alt="" loading="lazy" decoding="async" /> : <span aria-hidden="true">{iniciales(c.author)}</span>}<span class="sr">{c.author}</span></span>
        <b>{c.author}</b>
        {c.agent && (
          <span class="agente-de">
            {c.resp ? tx('agent of ', 'agente de ') : tx('agent', 'agente')}
            {c.respHref ? <a href={c.respHref}>{'@' + c.resp}</a> : c.resp ? '@' + c.resp : ''}
          </span>
        )}
        {c.rel && <span class="com-rol com-relacion" title={c.relWhy}>{c.rel}<span class="sr">{': ' + c.relWhy}</span></span>}
        {c.pending && <span class="com-pendiente" title={tx('Only you see it until you submit the review', 'Solo tú lo ves hasta que envíes la revisión')}><I n="circle-dashed" iconos={com.iconos} />{tx('Pending', 'Pendiente')}</span>}
        <time class="com-hora" title={c.title}>{c.at}</time>
        {c.edited && (c.canHistory
          ? <a class="com-editado" href={`${base}/comentarios/${c.id}/historial`} target="_blank" rel="noopener">{tx('edited', 'editado')}</a>
          : <span class="com-editado">{tx('edited', 'editado')} {c.editedAt}</span>)}
        {!c.deleted && !c.pending && <MenuComentario c={c} com={com} onCita={onCita} />}
      </header>
      {c.deleted ? (
        <p class="com-cuerpo mut">
          {tx('Comment deleted', 'Comentario borrado')}{c.deletedBy ? tx(` by ${c.deletedBy}`, ` por ${c.deletedBy}`) : ''} {c.deletedAt}.
          {c.canHistory && <> <a href={`${base}/comentarios/${c.id}/historial`} target="_blank" rel="noopener">{tx('View the text in the history', 'Ver el texto en el historial')}</a></>}
        </p>
      ) : edita ? (
        <Formulario borrador={'e:' + c.id} inicial={c.raw} rev={c.rev} etiqueta={tx('Comment text', 'Texto del comentario')} boton={tx('Save', 'Guardar')} cierra={() => setEdita(false)}
          accion={async (t, rev) => {
            const h = await envia(`${base}/comentarios/${c.id}/editar`, { body: t, base: rev })
            visto.current = '' // lo que escribió quien mira se ve ya
            com.pon(h)
          }} />
      ) : (
        <>
          {cambio && (
            <div class="vivo-aviso" role="status">
              <span>{tx('The suggestion changed since you saw it.', 'La sugerencia cambió desde que la viste.')}</span>
              <button type="button" class="btn btn-secundario btn-pequeno" onClick={() => { visto.current = c.html; repinta((n) => n + 1) }}>{tx('Update', 'Actualizar')}</button>
            </div>
          )}
          <div class="com-cuerpo" hx-disable=""><div class="prosa" dangerouslySetInnerHTML={{ __html: visto.current }} /></div>
          {!c.pending && <Reacciones c={c} com={com} base={base} />}
          {!c.canEdit && !c.pending && com.logueado && (
            <div class="com-acciones">
              <a class="btn btn-fantasma btn-pequeno" href={`${base}/comentarios/${c.id}/reportar`} hx-boost="false"><I n="flag" iconos={com.iconos} /><span>{tx('Report', 'Reportar')}</span></a>
            </div>
          )}
          {c.canEdit && (
            <div class="com-acciones">
              <button ref={botonEdita} type="button" class="btn btn-fantasma btn-pequeno" onClick={() => setEdita(true)}><I n="pencil" iconos={com.iconos} /><span>{tx('Edit', 'Editar')}</span></button>
              <button type="button" class="btn btn-fantasma btn-pequeno" onClick={borra}><I n="trash-2" iconos={com.iconos} /><span>{tx('Delete', 'Borrar')}</span></button>
            </div>
          )}
        </>
      )}
    </article>
  )
}

// nombreHilo dice de quién es el hilo y, si no es de una sola línea, sobre qué.
function nombreHilo(h) {
  const autor = h.comments[0] ? h.comments[0].author : ''
  const donde = h.start ? tx(`, lines ${h.start} to ${h.line}`, `, líneas ${h.start} a ${h.line}`) : h.line ? '' : tx(', on the whole file', ', sobre el archivo entero')
  return `${tx(`Thread by ${autor}`, `Hilo de ${autor}`)}${donde}`
}

function Hilo({ h, com, base, tx: numero }) {
  const borrador = `r:${base}:${h.id}` // lleva el proyecto, como la de un hilo nuevo (web/src/js/acceso.js)
  const [responde, setResponde] = useState(() => borradores.has(borrador))
  const botonResponde = useVuelveFoco(responde)
  const [vuelta, setVuelta] = useState(0) // citar remonta la caja con la cita ya puesta
  const cita = (texto) => {
    const antes = (borradores.get(borrador) || '').replace(/\s+$/, '')
    borradores.set(borrador, (antes ? antes + '\n\n' : '') + texto + '\n')
    setResponde(true)
    setVuelta((v) => v + 1)
  }
  const resuelve = async () => {
    try {
      com.pon(await envia(`${base}/comentarios/${h.id}/resolver`, { resolved: !h.resolved }))
    } catch (e) {
      com.avisa(e.message)
    }
  }
  return (
    <section class={'hilo cm-hilo' + (h.resolved ? ' hilo-resuelto' : '') + (h.pending ? ' hilo-pendiente' : '')} aria-label={nombreHilo(h)}>
      {h.start > 0 && <p class="cm-rango">{tx('Lines', 'Líneas')} {h.start}–{h.line}</p>}
      {h.line === 0 && <p class="cm-rango">{tx('On the whole file', 'Sobre el archivo entero')}</p>}
      {h.resolved && <p class="cm-resuelto"><I n="circle-check" iconos={com.iconos} /><span>{tx('Resolved', 'Resuelto')}{h.by ? tx(` by ${h.by}`, ` por ${h.by}`) : ''}</span></p>}
      {h.comments.map((c) => <Comentario key={c.id} c={c} com={com} base={base} hilo={h} onCita={com.puede && !h.pending ? cita : undefined} />)}
      {h.omitted > 0 && (
        <p class="hilo-pie">
          <a href={`${com.conversacion}?hilo=${h.id}&desde=2#c-${h.id}`}>{txn(h.omitted, ['%s more reply', '%s more replies'], ['Falta %s respuesta', 'Faltan %s respuestas'])}: {tx('read them in the conversation', 'léelas en la conversación')}</a>
        </p>
      )}
      {com.puede && !h.pending && (
        <div class="hilo-pie">
          {responde ? (
            <Formulario key={vuelta} borrador={borrador} etiqueta={tx('Your reply', 'Tu respuesta')} placeholder={tx('Reply in this thread', 'Responde en este hilo')} boton={tx('Reply', 'Responder')} cierra={() => setResponde(false)}
              accion={async (t) => com.pon(await envia(`${base}/cambio/${numero}/comentarios`, { body: t, thread: h.id }))} />
          ) : (
            <>
              <button ref={botonResponde} type="button" class="btn btn-fantasma btn-pequeno" onClick={() => setResponde(true)}><I n="corner-down-right" iconos={com.iconos} /><span>{tx('Reply', 'Responder')}</span></button>
              <button type="button" class="btn btn-fantasma btn-pequeno" onClick={resuelve}>
                <I n={h.resolved ? 'refresh-cw' : 'check'} iconos={com.iconos} /><span>{h.resolved ? tx('Reopen', 'Reabrir') : tx('Mark as resolved', 'Marcar como resuelto')}</span>
              </button>
            </>
          )}
        </div>
      )}
    </section>
  )
}

// Todo lo que cuelga de una fila del diff: sus hilos y, si se pidió, el formulario de un hilo nuevo.
// w = { clave, hilos, nuevo }; onAlto(clave, px) avisa del alto real para que la ventana virtual reserve el espacio.
// Un hilo nuevo trae además `desde` (primera línea) y `min` (la primera posible); ponDesde la cambia.
export function Colgante({ w, com, base, tx: numero, path, ancho, onAlto, cierraNuevo, ponDesde }) {
  const ref = useRef(null)
  useEffect(() => {
    const el = ref.current
    if (!el) return
    const mide = () => onAlto(w.clave, Math.ceil(el.getBoundingClientRect().height))
    mide()
    const ro = new ResizeObserver(mide)
    ro.observe(el)
    return () => ro.disconnect()
  }, [w.clave])
  const lado = w.clave[0] === 'o' ? 'old' : 'new'
  const linea = +w.clave.slice(1)
  // «Sugerir un cambio» precarga el bloque ```suggestion con el texto de las líneas; solo en el lado nuevo (en uno borrado no hay qué cambiar).
  const borrador = claveNuevo(base, numero, path, w.clave)
  const [vuelta, setVuelta] = useState(0) // «Sugerir un cambio» remonta la caja con el bloque ya escrito
  const sugiere = lado === 'new' && typeof w.texto === 'string'
  const rango = w.nuevo && w.desde < linea
  const sobre = { path, side: lado, line: linea, start: rango ? w.desde : undefined }
  useEffect(() => {
    if (!w.nuevo || desdes.get(borrador) === w.desde) return
    desdes.set(borrador, w.desde)
    apunta(borrador, borradores.get(borrador))
  }, [w.nuevo, w.desde, borrador])
  // Cambió el rango y el bloque sigue como lo puso el botón: se rehace, sin quitar el foco de donde está.
  const [sinFoco, setSinFoco] = useState(false)
  const yaPintado = useRef(false) // al montarse (se mudó de fila) la caja sí recibe el foco
  useEffect(() => {
    const antes = yaPintado.current
    yaPintado.current = true
    const puesto = sugeridos.get(borrador)
    if (!w.nuevo || !sugiere || !puesto || borradores.get(borrador) !== puesto) return
    const bloque = bloqueSugerencia(w.texto)
    if (bloque === puesto) return
    borradores.set(borrador, bloque)
    sugeridos.set(borrador, bloque)
    setSinFoco(antes)
    setVuelta((v) => v + 1)
  }, [w.nuevo, w.texto])
  const sugerir = () => {
    const bloque = bloqueSugerencia(w.texto)
    borradores.set(borrador, bloque)
    sugeridos.set(borrador, bloque)
    setSinFoco(false)
    setVuelta(vuelta + 1)
  }
  const lote = com.batch ? { boton: com.hilos.some((h) => h.pending) ? tx('Add to review', 'Añadir a la revisión') : tx('Start review', 'Empezar revisión'), accion: async (t) => com.pon(await envia(`${base}/cambio/${numero}/comentarios`, { body: t, ...sobre, pending: true })) } : undefined
  return (
    <div class="cm-col" ref={ref} style={{ width: ancho ? ancho + 'px' : undefined }}>
      {w.hilos.map((h) => <Hilo key={h.id} h={h} com={com} base={base} tx={numero} />)}
      {w.nuevo && (
        <div class="hilo cm-hilo cm-nuevo">
          <div class="hilo-pie">
            {w.min < linea && (
              <label class="cm-desde">
                <span>{tx('From line', 'Desde la línea')}</span>
                <input type="number" class="entrada" inputMode="numeric" min={w.min} max={linea} value={w.desde}
                  onChange={(e) => {
                    const n = Math.round(+e.currentTarget.value) || linea
                    const desde = Math.max(w.min, Math.min(linea, n))
                    e.currentTarget.value = desde
                    ponDesde(desde)
                  }} />
                <span>{tx(`to ${linea}`, `hasta la ${linea}`)}</span>
              </label>
            )}
            {sugiere && !borradores.get(borrador)?.includes('```suggestion') && (
              <button type="button" class="btn btn-fantasma btn-pequeno cm-sugerir" onClick={sugerir}>
                <I n="pencil" iconos={com.iconos} /><span>{tx('Suggest a change', 'Sugerir un cambio')}</span>
              </button>
            )}
            {sugiere && rango && <p class="mut cm-desde-nota">{tx(`A suggestion here replaces lines ${w.desde}–${linea} entirely.`, `Una sugerencia aquí sustituye las líneas ${w.desde}–${linea} enteras.`)}</p>}
            <Formulario key={borrador + vuelta} borrador={borrador} etiqueta={rango ? tx(`Comment on lines ${w.desde} to ${linea}`, `Comentario sobre las líneas ${w.desde} a ${linea}`) : tx(`Comment on line ${linea}`, `Comentario sobre la línea ${linea}`)} placeholder={rango ? tx('Comment on these lines. Markdown; @name notifies someone.', 'Comenta estas líneas. Markdown; @nombre avisa a alguien.') : tx('Comment on this line. Markdown; @name notifies someone.', 'Comenta esta línea. Markdown; @nombre avisa a alguien.')} boton={tx('Comment', 'Comentar')} cierra={cierraNuevo} extra={lote} foco={!sinFoco && !w.repuesto}
              accion={async (t) => com.pon(await envia(`${base}/cambio/${numero}/comentarios`, { body: t, ...sobre }))} />
          </div>
        </div>
      )}
    </div>
  )
}

// Lo que cuelga de una celda o de una fila (celdas.jsx): sus hilos y, si se pidió, el formulario de un hilo nuevo.
export function DeCelda({ hilos, nuevo, cierraNuevo, com, base, tx: numero, path, side, cell, nombre }) {
  const borrador = claveNuevo(base, numero, path, `celda-${side}${cell}`)
  return (
    <div class="cel-hilos">
      {hilos.map((h) => <Hilo key={h.id} h={h} com={com} base={base} tx={numero} />)}
      {nuevo && (
        <div class="hilo cm-hilo cm-nuevo">
          <div class="hilo-pie">
            <Formulario borrador={borrador} etiqueta={tx(`Comment on ${nombre}`, `Comentario sobre la ${nombre}`)} placeholder={tx(`Comment on ${nombre}. Markdown; @name notifies someone.`, `Comenta la ${nombre}. Markdown; @nombre avisa a alguien.`)} boton={tx('Comment', 'Comentar')} cierra={cierraNuevo}
              accion={async (t) => com.pon(await envia(`${base}/cambio/${numero}/comentarios`, { body: t, path, side, cell }))} />
          </div>
        </div>
      )}
    </div>
  )
}

// Los hilos sobre el archivo entero (line 0) y, si se pidió, el formulario de uno nuevo. nuevo: 'abre' o 'repuesto' (un
// borrador que volvió: no roba el foco).
export function DelArchivo({ hilos, nuevo, cierraNuevo, com, base, tx: numero, path }) {
  const borrador = claveNuevo(base, numero, path, 'archivo')
  const pon = async (datos) => com.pon(await envia(`${base}/cambio/${numero}/comentarios`, datos))
  const lote = com.batch ? { boton: com.hilos.some((h) => h.pending) ? tx('Add to review', 'Añadir a la revisión') : tx('Start review', 'Empezar revisión'), accion: (t) => pon({ body: t, path, pending: true }) } : undefined
  return (
    <div class="cel-hilos">
      {hilos.map((h) => <Hilo key={h.id} h={h} com={com} base={base} tx={numero} />)}
      {nuevo && (
        <div class="hilo cm-hilo cm-nuevo">
          <div class="hilo-pie">
            <Formulario borrador={borrador} etiqueta={tx('Comment on the whole file', 'Comentario sobre el archivo entero')} placeholder={tx('Comment on the whole file. Markdown; @name notifies someone.', 'Comenta el archivo entero. Markdown; @nombre avisa a alguien.')} boton={tx('Comment', 'Comentar')} cierra={cierraNuevo} extra={lote} foco={nuevo !== 'repuesto'}
              accion={(t) => pon({ body: t, path })} />
          </div>
        </div>
      )}
    </div>
  )
}

// Si quedó a medias un comentario sobre este archivo entero.
export const archivoAMedias = (base, numero, path) => !!borradores.get(claveNuevo(base, numero, path, 'archivo'))?.trim()

// Los hilos cuya línea ya no está en la versión actual de la propuesta: plegados sobre el diff, con el código que comentaban.
export function Viejos({ hilos, com, base, tx: numero, deCeldas }) {
  if (!hilos.length) return null
  const abiertos = hilos.reduce((n, h) => n + (h.resolved ? 0 : 1), 0)
  return (
    <details class="dv-viejos">
      <summary>
        {deCeldas
          ? txn(hilos.length, ['%s thread on a cell or row', '%s threads on cells or rows'], ['%s hilo sobre una celda o una fila', '%s hilos sobre celdas o filas'])
          : txn(hilos.length, ['%s thread from an earlier version', '%s threads from an earlier version'], ['%s hilo de una versión anterior', '%s hilos de una versión anterior'])}
        {abiertos > 0 && <span class="mut"> · {tx(`${abiertos} unresolved`, `${abiertos} sin resolver`)}</span>}
      </summary>
      {hilos.map((h) => (
        <section key={h.id} class="dv-viejo" aria-label={deCeldas ? tx(`Thread on cell or row ${h.cell}`, `Hilo sobre la celda o fila ${h.cell}`) : tx(`Thread on line ${h.line} of an earlier version`, `Hilo sobre la línea ${h.line} de una versión anterior`)}>
          {h.ctx?.length > 0 && (
            <pre class="dv-viejo-codigo">
              {h.ctx.map((l) => <span class={l.sel ? 'sel' : undefined}>{l.op + l.text + '\n'}</span>)}
            </pre>
          )}
          <Hilo h={h} com={com} base={base} tx={numero} />
        </section>
      ))}
    </details>
  )
}

// Panel fijo de la revisión por lotes: cuenta los pendientes de quien mira y los envía (comentar, revisado o con reparos) o descarta.
export function PanelRevision({ com, base, tx: numero }) {
  const n = com.hilos.reduce((k, h) => k + (h.pending ? 1 : 0), 0)
  const [abre, setAbre] = useState(false)
  const [estado, setEstado] = useState('comment')
  const [texto, setTexto] = useState('')
  const [ocupado, setOcupado] = useState(false)
  const [err, setErr] = useState('')
  const campo = useRef(null)
  const seccion = useRef(null)
  const botonEnvia = useRef(null)
  const cierra = () => {
    setAbre(false)
    requestAnimationFrame(() => botonEnvia.current?.focus())
  }
  useEffect(() => {
    if (abre && campo.current) campo.current.focus()
  }, [abre])
  if (!com.batch || !n) return null
  const opciones = [['comment', tx('Comment', 'Comentar'), tx('Publishes your comments without giving a verdict on the change.', 'Publica tus comentarios sin dar una opinión sobre el cambio.')]]
  if (com.puedeRevisar && !com.propio) opciones.push(['ok', tx('Reviewed, no concerns', 'Revisado, sin reparos'), tx('Marks the change as reviewed.', 'Marca el cambio como revisado.')])
  if (com.puedeRevisar) opciones.push(['concern', tx('With concerns', 'Con reparos'), tx('Leaves a concern open: it notifies the agent that landed the change.', 'Deja un reparo abierto: avisa al agente que entró el cambio.')])
  const accion = async (url, datos, error) => {
    if (ocupado) return
    setOcupado(true)
    setErr('')
    const diff = seccion.current?.closest('.diff')
    try {
      await envia(`${base}/cambio/${numero}/revision/lote/${url}`, datos)
      // El panel desaparece con los pendientes: el foco pasa a las líneas y se dice qué ocurrió.
      ;(diff?.querySelector('.dv-scroll') || diff?.querySelector('.dl-lista'))?.focus({ preventScroll: true })
      window.jighub?.anuncia(url === 'enviar' ? tx('Review submitted', 'Revisión enviada') : tx('Draft discarded', 'Borrador descartado'))
      setAbre(false)
      setTexto('')
      setEstado('comment')
      com.recarga()
    } catch (e) {
      setErr(e.message || error)
    }
    setOcupado(false)
  }
  const envio = () => (estado === 'concern' && !texto.trim() ? setErr(tx('Explain the concern: what you see and what you expected.', 'Explica el reparo: qué ves y qué esperabas.')) : accion('enviar', { state: estado, body: texto }))
  const descarta = async () => (await pregunta(txn(n, ['Discard the pending comment? This can’t be undone.', 'Discard the %s pending comments? This can’t be undone.'], ['¿Descartar el comentario pendiente? No se puede deshacer.', '¿Descartar los %s comentarios pendientes? No se puede deshacer.']), { aceptar: tx('Discard', 'Descartar'), peligro: true })) && accion('descartar', {})
  return (
    <section class="lote" ref={seccion} aria-label={tx('Your review', 'Tu revisión')} onKeyDown={(e) => { if (e.key === 'Escape' && abre && !(e.isComposing || e.keyCode === 229)) (e.stopPropagation(), cierra()) }}>
      <p class="lote-cuenta" role="status"><I n="circle-dashed" iconos={com.iconos} /><b>{tx('Your review:', 'Tu revisión:')}</b> {txn(n, ['%s pending comment', '%s pending comments'], ['%s comentario pendiente', '%s comentarios pendientes'])}</p>
      {abre && (
        <div class="lote-form">
          <fieldset class="lote-tipos">
            <legend class="sr">{tx('How to submit the review', 'Cómo enviar la revisión')}</legend>
            {opciones.map(([v, t, d]) => (
              <label class="lote-tipo"><input type="radio" name="lote-tipo" checked={estado === v} onChange={() => setEstado(v)} /><span><b>{t}</b><span class="mut">{d}</span></span></label>
            ))}
            {com.puedeRevisar && com.propio && <p class="mut">{tx('Part of this change is yours: someone else has to approve it.', 'El cambio es en parte tuyo: el visto bueno lo da otra persona.')}</p>}
          </fieldset>
          <label class="sr" for="lote-resumen">{estado === 'concern' ? tx('Summary (required)', 'Resumen (obligatorio)') : tx('Summary (optional)', 'Resumen (opcional)')}</label>
          <textarea ref={campo} id="lote-resumen" class="entrada" rows={3} value={texto} maxLength={40000}
            placeholder={estado === 'concern' ? tx('Explain the concern: what you see and what you expected.', 'Explica el reparo: qué ves y qué esperabas.') : tx('Review summary (optional)', 'Resumen de la revisión (opcional)')}
            onInput={(e) => setTexto(e.currentTarget.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) (e.preventDefault(), envio()) }} />
        </div>
      )}
      {err && <p class="campo-error" role="alert">{err}</p>}
      <div class="form-acciones">
        {abre ? (
          <>
            <button type="button" class="btn btn-primario btn-pequeno" disabled={ocupado} onClick={envio}>{tx('Submit review', 'Enviar revisión')}</button>
            <button type="button" class="btn btn-fantasma btn-pequeno" onClick={cierra}>{tx('Keep editing', 'Seguir editando')}</button>
          </>
        ) : (
          <>
            <button ref={botonEnvia} type="button" class="btn btn-primario btn-pequeno" onClick={() => setAbre(true)}>{tx('Submit review', 'Enviar revisión')}</button>
            <button type="button" class="btn btn-fantasma btn-pequeno" disabled={ocupado} onClick={descarta}>{tx('Discard', 'Descartar')}</button>
          </>
        )}
      </div>
    </section>
  )
}
