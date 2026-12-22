// Comentarios por línea dentro de la isla del diff. El servidor entrega los hilos ya con el markdown convertido a HTML seguro
// (internal/md); aquí solo se colocan, se escriben respuestas y se reacciona. Todo cambio vuelve del servidor como el hilo entero.
import { useState, useEffect, useRef, useCallback } from 'preact/hooks'
import { cambiaSugerencia } from '../js/visto.js'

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
    throw new Error('No hubo respuesta del servidor. Revisa tu conexión y reintenta.')
  }
  const j = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(j.error || (r.status === 401 ? 'Tu sesión expiró. Entra de nuevo.' : 'No se pudo guardar. Reintenta.'))
  return j
}

// Carga los hilos del cambio. Devuelve [estado, ponHilo, recarga]: ponHilo(h) reemplaza o añade un hilo; un hilo con `gone` desaparece.
// batch: este cambio admite revisión por lotes; puedeRevisar: quien mira puede dejar «revisado» o «con reparos» al enviarla;
// propio: el cambio es en parte suyo y solo puede dejar reparos.
export function useComentarios(base, tx) {
  const [st, setSt] = useState({ hilos: [], puede: false, logueado: false, emojis: [], listo: false })
  const carga = useRef(() => {})
  useEffect(() => {
    if (!base || !tx) return
    let ac = null
    const pide = (carga.current = () => {
      if (ac) ac.abort()
      ac = new AbortController()
      fetch(`${base}/cambio/${tx}/comentarios.json`, { credentials: 'same-origin', headers: { Accept: 'application/json' }, signal: ac.signal })
        .then((r) => (r.ok ? r.json() : Promise.reject(r.status)))
        .then((d) => setSt({ hilos: d.threads || [], puede: !!d.canComment, logueado: !!d.loggedIn, emojis: d.emojis || [], batch: !!d.batch, puedeRevisar: !!d.canReview, propio: !!d.ownChange, listo: true }))
        .catch((e) => {
          if (e && e.name === 'AbortError') return
          setSt((p) => ({ ...p, fallo: e === 401 ? 'Tu sesión venció. Entra de nuevo para ver y comentar.' : 'No pudimos cargar los comentarios de este cambio.' }))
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
  }, [base, tx])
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
// hasta que se envía o se cancela, y la respuesta o la edición a medias vuelven abiertas.
const borradores = new Map()

function Campo({ valor, setValor, placeholder, etiqueta, enviar, cancelar, foco, quieto }) {
  const ref = useRef(null)
  const [id] = useState(() => `cm-caja-${++cajas}`)
  useEffect(() => {
    // La que vuelve al pintarse su fila no mueve el desplazamiento.
    if (foco && ref.current) ref.current.focus({ preventScroll: quieto })
  }, [])
  return (
    <>
      <label class="sr" for={id}>{etiqueta}</label>
      <textarea id={id} ref={ref} class="entrada" rows={3} value={valor} placeholder={placeholder} maxLength={40000}
        onInput={(e) => setValor(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) (e.preventDefault(), enviar())
          else if (e.key === 'Escape' && cancelar) (e.stopPropagation(), cancelar())
        }} />
    </>
  )
}

// Un formulario de una caja de texto con Enviar y Cancelar. accion(texto) devuelve una promesa.
// extra = { boton, accion }: un segundo botón (secundario) que usa su propia acción, como «Empezar revisión».
function Formulario({ borrador, inicial = '', placeholder, etiqueta, boton, accion, cierra, foco = true, extra }) {
  const [vuelve] = useState(() => borradores.has(borrador))
  const [t, setT] = useState(() => borradores.get(borrador) ?? inicial)
  const escribe = (v) => {
    borradores.set(borrador, v)
    setT(v)
  }
  const cancela = () => {
    borradores.delete(borrador)
    cierra()
  }
  const [ocupado, setOcupado] = useState(false)
  const [err, setErr] = useState('')
  const enviar = async (acc = accion) => {
    if (ocupado) return
    if (!t.trim()) return setErr('Escribe algo antes de enviar.')
    setOcupado(true)
    setErr('')
    try {
      await acc(t)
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
      <div class="form-acciones">
        <button type="button" class="btn btn-primario btn-pequeno" disabled={ocupado} onClick={() => enviar()}>{boton}</button>
        {extra && <button type="button" class="btn btn-pequeno" disabled={ocupado} onClick={() => enviar(extra.accion)}>{extra.boton}</button>}
        <button type="button" class="btn btn-fantasma btn-pequeno" onClick={cancela}>Cancelar</button>
        <span class="mut composer-ayuda"><kbd>⌘</kbd> <kbd>↵</kbd> envía · <kbd>Esc</kbd> cancela</span>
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
          <button ref={botonAbre} type="button" class="reac" aria-label="Añadir una reacción" aria-expanded={abre} onClick={() => setAbre(!abre)}><I n="smile-plus" iconos={com.iconos} /></button>
          {abre && (
            <div class="reac-lista" role="group" aria-label="Reacciones">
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

function Comentario({ c, com, base, hilo }) {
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
      ? '¿Borrar este comentario pendiente? Se elimina y no queda en el historial; nadie más lo ha visto.'
      : c.hidden
        ? '¿Borrar este comentario? Deja de verse. Como está oculto, solo quienes moderan el proyecto pueden leerlo en el historial. Los correos o avisos que ya salieron no se pueden retirar.'
        : c.mine
          ? '¿Borrar este comentario? Deja de verse. Tú y quienes moderan el proyecto aún podéis leerlo en el historial. Los correos o avisos que ya salieron no se pueden retirar.'
          : '¿Borrar este comentario? Deja de verse. Quien lo escribió y quienes moderan el proyecto aún pueden leerlo en el historial. Los correos o avisos que ya salieron no se pueden retirar.'
    if (!window.confirm(aviso)) return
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
            {c.resp ? 'agente de ' : 'agente'}
            {c.respHref ? <a href={c.respHref}>{'@' + c.resp}</a> : c.resp ? '@' + c.resp : ''}
          </span>
        )}
        {c.pending && <span class="com-pendiente" title="Solo tú lo ves hasta que envíes la revisión"><I n="circle-dashed" iconos={com.iconos} />Pendiente</span>}
        <time class="com-hora" title={c.title}>{c.at}</time>
        {c.edited && (c.canHistory
          ? <a class="com-editado" href={`${base}/comentarios/${c.id}/historial`} target="_blank" rel="noopener">editado</a>
          : <span class="com-editado">editado {c.editedAt}</span>)}
      </header>
      {c.deleted ? (
        <p class="com-cuerpo mut">
          Comentario borrado{c.deletedBy ? ` por ${c.deletedBy}` : ''} {c.deletedAt}.
          {c.canHistory && <> <a href={`${base}/comentarios/${c.id}/historial`} target="_blank" rel="noopener">Ver el texto en el historial</a></>}
        </p>
      ) : edita ? (
        <Formulario borrador={'e:' + c.id} inicial={c.raw} etiqueta="Texto del comentario" boton="Guardar" cierra={() => setEdita(false)}
          accion={async (t) => {
            const h = await envia(`${base}/comentarios/${c.id}/editar`, { body: t })
            visto.current = '' // lo que escribió quien mira se ve ya
            com.pon(h)
          }} />
      ) : (
        <>
          {cambio && (
            <div class="vivo-aviso" role="status">
              <span>La sugerencia cambió desde que la viste.</span>
              <button type="button" class="btn btn-secundario btn-pequeno" onClick={() => { visto.current = c.html; repinta((n) => n + 1) }}>Actualizar</button>
            </div>
          )}
          <div class="com-cuerpo" hx-disable=""><div class="prosa" dangerouslySetInnerHTML={{ __html: visto.current }} /></div>
          {!c.pending && <Reacciones c={c} com={com} base={base} />}
          {!c.canEdit && !c.pending && com.logueado && (
            <div class="com-acciones">
              <a class="btn btn-fantasma btn-pequeno" href={`${base}/comentarios/${c.id}/reportar`} hx-boost="false"><I n="flag" iconos={com.iconos} /><span>Reportar</span></a>
            </div>
          )}
          {c.canEdit && (
            <div class="com-acciones">
              <button ref={botonEdita} type="button" class="btn btn-fantasma btn-pequeno" onClick={() => setEdita(true)}><I n="pencil" iconos={com.iconos} /><span>Editar</span></button>
              <button type="button" class="btn btn-fantasma btn-pequeno" onClick={borra}><I n="trash-2" iconos={com.iconos} /><span>Borrar</span></button>
            </div>
          )}
        </>
      )}
    </article>
  )
}

function Hilo({ h, com, base, tx }) {
  const [responde, setResponde] = useState(() => borradores.has('r:' + h.id))
  const botonResponde = useVuelveFoco(responde)
  const resuelve = async () => {
    try {
      com.pon(await envia(`${base}/comentarios/${h.id}/resolver`, { resolved: !h.resolved }))
    } catch (e) {
      com.avisa(e.message)
    }
  }
  return (
    <section class={'hilo cm-hilo' + (h.resolved ? ' hilo-resuelto' : '') + (h.pending ? ' hilo-pendiente' : '')} aria-label={`Hilo de ${h.comments[0] ? h.comments[0].author : ''}`}>
      {h.resolved && <p class="cm-resuelto"><I n="circle-check" iconos={com.iconos} /><span>Resuelto{h.by ? ` por ${h.by}` : ''}</span></p>}
      {h.comments.map((c) => <Comentario key={c.id} c={c} com={com} base={base} hilo={h} />)}
      {com.puede && !h.pending && (
        <div class="hilo-pie">
          {responde ? (
            <Formulario borrador={'r:' + h.id} etiqueta="Tu respuesta" placeholder="Responde en este hilo" boton="Responder" cierra={() => setResponde(false)}
              accion={async (t) => com.pon(await envia(`${base}/cambio/${tx}/comentarios`, { body: t, thread: h.id }))} />
          ) : (
            <>
              <button ref={botonResponde} type="button" class="btn btn-fantasma btn-pequeno" onClick={() => setResponde(true)}><I n="corner-down-right" iconos={com.iconos} /><span>Responder</span></button>
              <button type="button" class="btn btn-fantasma btn-pequeno" onClick={resuelve}>
                <I n={h.resolved ? 'refresh-cw' : 'check'} iconos={com.iconos} /><span>{h.resolved ? 'Reabrir' : 'Marcar como resuelto'}</span>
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
export function Colgante({ w, com, base, tx, path, ancho, onAlto, cierraNuevo }) {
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
  // «Sugerir un cambio» precarga el bloque ```suggestion con el texto de la línea; solo en el lado nuevo (en uno borrado no hay qué cambiar).
  const borrador = `n:${base}:${tx}:${path}:${w.clave}`
  const [vuelta, setVuelta] = useState(0) // «Sugerir un cambio» remonta la caja con el bloque ya escrito
  const sugiere = lado === 'new' && typeof w.texto === 'string' && !w.texto.includes('\n')
  const lote = com.batch ? { boton: com.hilos.some((h) => h.pending) ? 'Añadir a la revisión' : 'Empezar revisión', accion: async (t) => com.pon(await envia(`${base}/cambio/${tx}/comentarios`, { body: t, path, side: lado, line: linea, pending: true })) } : undefined
  return (
    <div class="cm-col" ref={ref} style={{ width: ancho ? ancho + 'px' : undefined }}>
      {w.hilos.map((h) => <Hilo key={h.id} h={h} com={com} base={base} tx={tx} />)}
      {w.nuevo && (
        <div class="hilo cm-hilo cm-nuevo">
          <div class="hilo-pie">
            {sugiere && !borradores.get(borrador)?.includes('```suggestion') && (
              <button type="button" class="btn btn-fantasma btn-pequeno cm-sugerir" onClick={() => { borradores.set(borrador, '```suggestion\n' + w.texto + '\n```'); setVuelta(vuelta + 1) }}>
                <I n="pencil" iconos={com.iconos} /><span>Sugerir un cambio</span>
              </button>
            )}
            <Formulario key={borrador + vuelta} borrador={borrador} etiqueta={`Comentario sobre la línea ${linea}`} placeholder="Comenta esta línea. Markdown; @nombre avisa a alguien." boton="Comentar" cierra={cierraNuevo} extra={lote}
              accion={async (t) => com.pon(await envia(`${base}/cambio/${tx}/comentarios`, { body: t, path, side: lado, line: linea }))} />
          </div>
        </div>
      )}
    </div>
  )
}

// Panel fijo de la revisión por lotes: cuenta los pendientes de quien mira y los envía (comentar, revisado o con reparos) o descarta.
export function PanelRevision({ com, base, tx }) {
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
  const opciones = [['comment', 'Comentar', 'Publica tus comentarios sin dar una opinión sobre el cambio.']]
  if (com.puedeRevisar && !com.propio) opciones.push(['ok', 'Revisado, sin reparos', 'Marca el cambio como revisado.'])
  if (com.puedeRevisar) opciones.push(['concern', 'Con reparos', 'Deja un reparo abierto: avisa al agente que entró el cambio.'])
  const accion = async (url, datos, error) => {
    if (ocupado) return
    setOcupado(true)
    setErr('')
    const diff = seccion.current?.closest('.diff')
    try {
      await envia(`${base}/cambio/${tx}/revision/lote/${url}`, datos)
      // El panel desaparece con los pendientes: el foco pasa a las líneas y se dice qué ocurrió.
      ;(diff?.querySelector('.dv-scroll') || diff?.querySelector('.dl-lista'))?.focus({ preventScroll: true })
      window.jighub?.anuncia(url === 'enviar' ? 'Revisión enviada' : 'Borrador descartado')
      setAbre(false)
      setTexto('')
      setEstado('comment')
      com.recarga()
    } catch (e) {
      setErr(e.message || error)
    }
    setOcupado(false)
  }
  const envio = () => (estado === 'concern' && !texto.trim() ? setErr('Explica el reparo: qué ves y qué esperabas.') : accion('enviar', { state: estado, body: texto }))
  const descarta = () => window.confirm(`¿Descartar ${n === 1 ? 'el comentario pendiente' : `los ${n} comentarios pendientes`}? No se puede deshacer.`) && accion('descartar', {})
  return (
    <section class="lote" ref={seccion} aria-label="Tu revisión" onKeyDown={(e) => { if (e.key === 'Escape' && abre) (e.stopPropagation(), cierra()) }}>
      <p class="lote-cuenta" role="status"><I n="circle-dashed" iconos={com.iconos} /><b>Tu revisión:</b> {n === 1 ? '1 comentario pendiente' : `${n} comentarios pendientes`}</p>
      {abre && (
        <div class="lote-form">
          <fieldset class="lote-tipos">
            <legend class="sr">Cómo enviar la revisión</legend>
            {opciones.map(([v, t, d]) => (
              <label class="lote-tipo"><input type="radio" name="lote-tipo" checked={estado === v} onChange={() => setEstado(v)} /><span><b>{t}</b><span class="mut">{d}</span></span></label>
            ))}
            {com.puedeRevisar && com.propio && <p class="mut">El cambio es en parte tuyo: el visto bueno lo da otra persona.</p>}
          </fieldset>
          <label class="sr" for="lote-resumen">{estado === 'concern' ? 'Resumen (obligatorio)' : 'Resumen (opcional)'}</label>
          <textarea ref={campo} id="lote-resumen" class="entrada" rows={3} value={texto} maxLength={40000}
            placeholder={estado === 'concern' ? 'Explica el reparo: qué ves y qué esperabas.' : 'Resumen de la revisión (opcional)'}
            onInput={(e) => setTexto(e.currentTarget.value)}
            onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) (e.preventDefault(), envio()) }} />
        </div>
      )}
      {err && <p class="campo-error" role="alert">{err}</p>}
      <div class="form-acciones">
        {abre ? (
          <>
            <button type="button" class="btn btn-primario btn-pequeno" disabled={ocupado} onClick={envio}>Enviar revisión</button>
            <button type="button" class="btn btn-fantasma btn-pequeno" onClick={cierra}>Seguir editando</button>
          </>
        ) : (
          <>
            <button ref={botonEnvia} type="button" class="btn btn-primario btn-pequeno" onClick={() => setAbre(true)}>Enviar revisión</button>
            <button type="button" class="btn btn-fantasma btn-pequeno" disabled={ocupado} onClick={descarta}>Descartar</button>
          </>
        )}
      </div>
    </section>
  )
}
