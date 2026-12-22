// Isla del diff. El servidor pinta <div data-island="diff" data-src data-tx data-why data-iconos data-sintaxis>; esta isla pide data-src
// (JSON con los archivos y su diff unificado) y pinta una lista de archivos y el diff del elegido, virtualizado a filas de 24 px.
//
// Limitación conocida: como solo existen en el DOM las ~60 filas visibles, Ctrl+F del navegador solo encuentra esas.
// Con el foco dentro del diff, Ctrl/Cmd+F y «/» abren la búsqueda propia, que recorre todo el archivo.
import { render, Fragment } from 'preact'
import { useState, useEffect, useLayoutEffect, useMemo, useRef, useCallback } from 'preact/hooks'
import { Colgante, PanelRevision, useComentarios, envia } from './comentarios.jsx'
import { alPintar } from '../js/visto.js'
import { trozos, entre } from '../js/color-diff.js'
import { consulta, recuerdaMotivos, dice, sello } from '../js/motivo.js'
import { abreHoja, cierraHoja, pintaCambio, notaHoja } from '../js/hoja-autoria.js'

const RH = 24 // alto de una fila del diff
// Atajos de una sola tecla: el diálogo de ayuda del shell los puede apagar (WCAG 2.1.4).
const atajosOn = () => !window.jighub || !window.jighub.atajos || window.jighub.atajos()
const LH = 32 // alto de un archivo en la lista
const SOBRA = 12 // filas extra arriba y abajo de la ventana visible
const PLEGAR_DESDE = 16 // una racha de contexto más larga se pliega
const PLEGAR_DEJA = 3 // líneas de contexto que se dejan a cada lado del pliegue
const TOPE_LINEA = 2000 // las líneas más largas se cortan al pintar

const K = { ctx: 0, add: 1, del: 2, hunk: 3, pliegue: 4, meta: 5 }
// Las filas que tienen autoría, con el nombre que les da motivo.js.
const CON_AUTOR = { [K.ctx]: 'ctx', [K.add]: 'add', [K.del]: 'del' }
const lineaDe = (r) => (r && CON_AUTOR[r[0]] ? { tipo: CON_AUTOR[r[0]], viejo: r[1], nuevo: r[2] } : null)
// El número de la fila que se ve en pantallas estrechas: el viejo solo en lo eliminado.
const numeroDe = (r) => (r[0] === K.del ? r[1] : r[2])
let contador = 0
// Estado que sobrevive a un intercambio de htmx: archivo elegido y desplazamiento de cada uno, por fuente.
const recuerdo = new Map()

const I = ({ n, iconos }) => (
  <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#${n}`} /></svg>
)

// ---------- datos ----------
async function pide(url, signal) {
  let r
  try {
    r = await fetch(url, { headers: { Accept: 'application/json' }, credentials: 'same-origin', signal })
  } catch (e) {
    if (e && e.name === 'AbortError') throw e
    throw { status: 0 }
  }
  if (!r.ok) throw { status: r.status }
  try {
    return await r.json()
  } catch {
    throw { status: -1 }
  }
}

function textoError(st) {
  if (st === 0) return 'No hubo respuesta del servidor. Revisa tu conexión y reintenta.'
  if (st === -1) return 'La respuesta del servidor no es un diff válido. Reintenta; si sigue igual, avisa al equipo.'
  if (st === 401) return 'Tu sesión expiró. Entra de nuevo y reintenta.'
  if (st === 403) return 'No tienes permiso para ver este cambio.'
  if (st === 404) return 'Este cambio ya no existe o su diff todavía no se puede calcular.'
  if (st === 429) return 'Demasiadas peticiones seguidas. Espera unos segundos y reintenta.'
  return `El servidor falló (${st}). Reintenta en unos segundos.`
}

// Lo que la persona marcó como visto en este cambio (GET vistos.json): ruta → hash del diff que vio. Solo hay casilla si el
// servidor dice canMark; en las páginas sin esa ruta (la propuesta, la comparación) la petición falla y no se muestra nada.
function useVistos(base, tx) {
  const [st, setSt] = useState({ puede: false, vistos: {} })
  useEffect(() => {
    if (!base || !tx) return
    const ac = new AbortController()
    pide(`${base}/cambio/${tx}/vistos.json`, ac.signal).then(
      (d) => setSt({ puede: !!(d && d.canMark), vistos: (d && d.seen) || {} }),
      () => {},
    )
    return () => ac.abort()
  }, [base, tx])
  return [st, setSt]
}

// Misma forma que el contador que pinta el servidor en la pestaña (filesTabCount, internal/web/vistos.go).
const textoVistos = (total, vistos) => (vistos > 0 ? `${vistos} de ${total} vistos` : String(total))

// ---------- análisis del diff unificado ----------
// Cada fila es un arreglo [tipo, númeroViejo, númeroNuevo, texto, ...]; los arreglos pesan poco con miles de líneas. El quinto
// dato es, en un tramo, las líneas sin cambios que se salta y, en una línea, su posición en el diff (para su color).
function analiza(texto) {
  const ls = texto.split('\n')
  if (ls.length && ls[ls.length - 1] === '') ls.pop()
  const raw = []
  let i = 0, o = 0, n = 0, finNuevo = 1, ancho = 0
  while (i < ls.length && !ls[i].startsWith('@@')) i++ // salta '--- a/..' y '+++ b/..'
  for (; i < ls.length; i++) {
    const t = ls[i]
    const c = t.charCodeAt(0)
    if (c === 64) {
      const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@ ?(.*)$/.exec(t)
      if (m) {
        o = +m[1]
        n = +m[2]
        raw.push([K.hunk, o, n, m[3], Math.max(0, n - finNuevo)])
        continue
      }
    }
    if (c === 92) {
      raw.push([K.meta, 0, 0, /no newline/i.test(t) ? 'Sin salto de línea al final del archivo' : t.slice(2)])
      continue
    }
    let tipo = K.ctx, txt = c === 32 ? t.slice(1) : t
    if (c === 43) (tipo = K.add), (txt = t.slice(1))
    else if (c === 45) (tipo = K.del), (txt = t.slice(1))
    if (txt.length > TOPE_LINEA) txt = txt.slice(0, TOPE_LINEA) + '…'
    const len = txt.indexOf('\t') < 0 ? txt.length : txt.replace(/\t/g, '    ').length
    if (len > ancho) ancho = len
    if (tipo === K.add) raw.push([tipo, 0, n++, txt, i])
    else if (tipo === K.del) raw.push([tipo, o++, 0, txt, i])
    else raw.push([tipo, o++, n++, txt, i])
    finNuevo = n
  }
  return { raw, ancho: Math.min(ancho, 320) }
}

// Pliega las rachas largas de contexto. abiertos = inicios de pliegue que el usuario expandió; todo = búsqueda activa.
function aplana(raw, abiertos, todo, conHilo) {
  const out = []
  for (let i = 0; i < raw.length; ) {
    if (raw[i][0] !== K.ctx) {
      out.push(raw[i++])
      continue
    }
    let j = i
    while (j < raw.length && raw[j][0] === K.ctx) j++
    const largo = j - i
    let hilos = false
    if (conHilo) for (let k = i; k < j && !hilos; k++) hilos = conHilo(claveFila(raw[k]))
    if (largo > PLEGAR_DESDE && !todo && !abiertos.includes(i) && !hilos) {
      for (let k = i; k < i + PLEGAR_DEJA; k++) out.push(raw[k])
      out.push([K.pliegue, i, largo - 2 * PLEGAR_DEJA])
      for (let k = j - PLEGAR_DEJA; k < j; k++) out.push(raw[k])
    } else for (let k = i; k < j; k++) out.push(raw[k])
    i = j
  }
  return out
}

// ---------- ventana virtual ----------
// Devuelve [desde, hasta) de las filas a pintar según el desplazamiento del contenedor.
function useVentana(el, total, alto) {
  const [v, setV] = useState([0, 50])
  useLayoutEffect(() => {
    if (!el) return
    let raf = 0
    const calc = () => {
      raf = 0
      const a = Math.max(0, Math.floor(el.scrollTop / alto) - SOBRA)
      const b = Math.min(total, Math.ceil((el.scrollTop + el.clientHeight) / alto) + SOBRA)
      setV((p) => (p[0] === a && p[1] === b ? p : [a, b]))
    }
    const pide = () => {
      if (!raf) raf = requestAnimationFrame(calc)
    }
    calc()
    el.addEventListener('scroll', pide, { passive: true })
    const ro = new ResizeObserver(pide)
    ro.observe(el)
    return () => {
      el.removeEventListener('scroll', pide)
      ro.disconnect()
      if (raf) cancelAnimationFrame(raf)
    }
  }, [el, total, alto])
  return v
}

// Índice de la fila que contiene la posición y: el mayor i con offsets[i] <= y.
function filaEn(offsets, y) {
  let lo = 0, hi = offsets.length - 1
  while (lo < hi) {
    const m = (lo + hi + 1) >> 1
    if (offsets[m] <= y) lo = m
    else hi = m - 1
  }
  return lo
}

// Como useVentana, pero con filas de alto distinto (los comentarios miden lo que miden): offsets[i] es el inicio de la fila i.
function useVentanaVar(el, offsets) {
  const [v, setV] = useState([0, 50])
  useLayoutEffect(() => {
    if (!el) return
    const n = offsets.length - 1
    let raf = 0
    const calc = () => {
      raf = 0
      const a = Math.max(0, filaEn(offsets, el.scrollTop - SOBRA * RH))
      const b = Math.min(n, filaEn(offsets, el.scrollTop + el.clientHeight + SOBRA * RH) + 1)
      setV((p) => (p[0] === a && p[1] === b ? p : [a, b]))
    }
    const pide = () => {
      if (!raf) raf = requestAnimationFrame(calc)
    }
    calc()
    el.addEventListener('scroll', pide, { passive: true })
    const ro = new ResizeObserver(pide)
    ro.observe(el)
    return () => {
      el.removeEventListener('scroll', pide)
      ro.disconnect()
      if (raf) cancelAnimationFrame(raf)
    }
  }, [el, offsets])
  return v
}

// Clave de una fila para colgarle comentarios: «n12» (línea 12 del lado nuevo) u «o7» (línea 7 del lado viejo); null si no se comenta.
const claveFila = (r) => (r[0] === K.add || r[0] === K.ctx ? 'n' + r[2] : r[0] === K.del ? 'o' + r[1] : null)

// Lleva la fila que empieza en `top` px a la vista con el mínimo desplazamiento (o centrada si centra).
function muestraFila(el, top, alto, centra) {
  if (centra) el.scrollTop = Math.max(0, top - el.clientHeight / 2 + alto / 2)
  else if (top < el.scrollTop) el.scrollTop = top
  else if (top + alto > el.scrollTop + el.clientHeight) el.scrollTop = top + alto - el.clientHeight
}

// ---------- piezas ----------
const partePath = (p) => {
  const k = p.lastIndexOf('/')
  return k < 0 ? ['', p] : [p.slice(0, k + 1), p.slice(k + 1)]
}
const ICONO_OP = { add: 'file-plus', delete: 'file-minus', rename: 'arrow-right', modify: 'file' }
const TEXTO_OP = { add: 'Añadido', delete: 'Eliminado', rename: 'Renombrado', modify: 'Modificado' }
const plural = (n, a, b) => `${n.toLocaleString('es')} ${n === 1 ? a : b}`

function Delta({ a, r }) {
  return (
    <span class="dl-delta">
      {a > 0 && <span class="mas">+{a.toLocaleString('es')}</span>}
      {r > 0 && <span class="menos">−{r.toLocaleString('es')}</span>}
    </span>
  )
}

// El texto de una línea: sus trozos de color y, encima, las coincidencias de la búsqueda.
function pinta(txt, hl, q, activa) {
  const partes = trozos(txt, hl)
  const color = (ps) => ps.map(([t, c]) => (c ? <span class={'hl-' + c}>{t}</span> : t))
  if (!q) return hl ? color(partes) : txt
  const t = txt.toLowerCase(), out = []
  let desde = 0, pos, primera = true
  while ((pos = t.indexOf(q, desde)) >= 0) {
    if (pos > desde) out.push(color(entre(partes, desde, pos)))
    out.push(<mark class={activa && primera ? 'act' : undefined}>{color(entre(partes, pos, pos + q.length))}</mark>)
    primera = false
    desde = pos + q.length
  }
  if (!out.length) return color(partes)
  if (desde < txt.length) out.push(color(entre(partes, desde, txt.length)))
  return out
}

// El color se pide aparte, después de pintar el diff y solo del archivo que se mira. Si no llega, el diff se queda sin color.
function useColor(src, file) {
  const guardados = useRef(new Map())
  const [, repinta] = useState(0)
  const clave = file && file.diff && !file.binary ? file.path : ''
  useEffect(() => {
    if (!clave || guardados.current.has(src + '\n' + clave)) return
    const ac = new AbortController()
    pide(`${src}${src.includes('?') ? '&' : '?'}color=1&archivo=${encodeURIComponent(clave)}`, ac.signal).then(
      (d) => {
        if (!d || !Array.isArray(d.hl)) return
        guardados.current.set(src + '\n' + clave, d.hl)
        repinta((n) => n + 1)
      },
      () => {},
    )
    return () => ac.abort()
  }, [src, clave])
  return clave ? guardados.current.get(src + '\n' + clave) : undefined
}

function Fila({ r, i, q, cur, activa, abre, iconos, comenta, color }) {
  const k = r[0]
  if (k === K.hunk)
    return (
      <div class="hk">
        <span>
          Línea {r[2]}
          {r[4] > 0 && `, tras ${plural(r[4], 'línea', 'líneas')} sin cambios`}
        </span>
        {r[3] && <span class="sec">{r[3]}</span>}
      </div>
    )
  if (k === K.pliegue)
    return (
      <button type="button" class="pl" onClick={() => abre(r[1])}>
        <span><I n="chevrons-up-down" iconos={iconos} />Mostrar {plural(r[2], 'línea', 'líneas')} sin cambios</span>
      </button>
    )
  if (k === K.meta)
    return (
      <div class="f f-meta" data-i={i}>
        <span class="g"><span class="no" /><span class="no" /><span class="sg" /></span>
        <span class="c">{r[3]}</span>
      </div>
    )
  const clase = k === K.add ? 'f f-add' : k === K.del ? 'f f-del' : 'f f-ctx'
  return (
    <div class={clase + (cur ? ' cur' : '')} data-i={i}>
      <span class="g">
        {comenta && (
          <button type="button" class="cm-mas" tabindex={-1} aria-label={`Comentar la línea ${k === K.del ? r[1] : r[2]}`} title="Comentar esta línea" onClick={() => comenta(i)}>
            <I n="message-square-plus" iconos={iconos} />
          </button>
        )}
        <span class="no">{r[1] || ''}</span>
        <span class="no">{r[2] || ''}</span>
        <span class="sg">{k === K.add ? '+' : k === K.del ? '−' : ''}</span>
      </span>
      <span class="c">{pinta(r[3], color && color[r[4]], q, activa)}</span>
    </div>
  )
}

function Estado({ icono, titulo, texto, iconos, error, accion }) {
  return (
    <div class={'dv-estado' + (error ? ' error' : '')}>
      <I n={icono} iconos={iconos} />
      <h2>{titulo}</h2>
      {texto && <p>{texto}</p>}
      {accion}
    </div>
  )
}

// Lo que se oye al mover el cursor por las líneas.
function diceFila(r) {
  const [k] = r
  if (k === K.hunk) return `Bloque desde la línea ${r[2]}${r[3] ? `: ${r[3]}` : ''}`
  if (k === K.pliegue) return `${plural(r[2], 'línea', 'líneas')} sin cambios, plegadas`
  if (k === K.meta) return r[3]
  const [tipo, n] = k === K.add ? ['Añadida', r[2]] : k === K.del ? ['Eliminada', r[1]] : ['Contexto', r[2]]
  return `${tipo}, línea ${n}: ${r[3].trim() || 'en blanco'}`
}

// ---------- lista de archivos ----------
function Lista({ files, vis, sel, onSel, filtro, setFiltro, resumen, uid, iconos, cierra, vv }) {
  const [el, setEl] = useState(null)
  const [a, b] = useVentana(el, vis.length, LH)
  const pos = vis.indexOf(sel)
  useEffect(() => {
    if (el && pos >= 0) muestraFila(el, pos * LH, LH)
  }, [el, pos])
  const tecla = (e) => {
    const mueve = (p) => {
      if (!vis.length) return
      e.preventDefault()
      onSel(vis[Math.max(0, Math.min(vis.length - 1, p))])
    }
    if (e.key === 'ArrowDown') mueve(pos + 1)
    else if (e.key === 'ArrowUp') mueve(pos < 0 ? 0 : pos - 1)
    else if (e.key === 'Home') mueve(0)
    else if (e.key === 'End') mueve(vis.length - 1)
    else if (e.key === 'PageDown') mueve(pos + 10)
    else if (e.key === 'PageUp') mueve(pos - 10)
    else if (e.key === 'Enter') cierra()
  }
  return (
    <aside class="dl" aria-label="Archivos del cambio" onKeyDown={(e) => e.key === 'Escape' && cierra()}>
      <div class="dl-cab">
        <div class="dl-titulo">{resumen}{vv.puede && <span class="dl-vistos">{vv.n} de {files.length} vistos</span>}<button type="button" class="boton-icono dl-cerrar" aria-label="Cerrar la lista de archivos" onClick={cierra}><I n="x" iconos={iconos} /></button></div>
        <div class="dl-filtro">
          <I n="search" iconos={iconos} />
          <label class="sr" for={`dl-f-${uid}`}>Filtrar archivos</label>
          <input id={`dl-f-${uid}`} type="search" placeholder="Filtrar archivos" value={filtro} autocomplete="off" spellcheck={false}
            onInput={(e) => setFiltro(e.currentTarget.value)}
            onKeyDown={(e) => { if (e.key === 'ArrowDown' && el) { e.preventDefault(); el.focus() } }} />
        </div>
      </div>
      <div class="dl-lista" ref={setEl} role="listbox" tabindex={0} aria-label="Archivos"
        aria-activedescendant={pos >= 0 ? `dl-${uid}-${sel}` : undefined} onKeyDown={tecla}>
        {vis.length === 0 ? (
          <p class="dl-nada" role="status">{filtro ? `Ningún archivo coincide con «${filtro}».` : 'Sin archivos.'}</p>
        ) : (
          <div class="dl-lienzo" style={{ height: vis.length * LH + 'px' }}>
            {vis.slice(a, b).map((fi, k) => {
              const f = files[fi]
              const [dir, nom] = partePath(f.path)
              const visto = vv.puede && vv.es(f)
              return (
                <div key={fi} id={`dl-${uid}-${fi}`} class="dl-item" role="option" data-op={f.op} data-visto={visto ? 'si' : undefined} aria-selected={fi === sel}
                  style={{ top: (a + k) * LH + 'px' }} title={f.old_path ? `${f.old_path} → ${f.path}` : f.path}
                  onClick={() => { onSel(fi); cierra() }}>
                  {vv.puede && (
                    <input type="checkbox" class="dl-visto" tabindex={-1} checked={visto} aria-label={`Marcar ${f.path} como visto`}
                      onClick={(e) => e.stopPropagation()} onChange={(e) => vv.marca(f, e.currentTarget.checked)} />
                  )}
                  <I n={ICONO_OP[f.op] || 'file'} iconos={iconos} />
                  <span class="sr">{visto ? 'Visto. ' : ''}{TEXTO_OP[f.op] || ''}:</span>
                  <span class="dl-ruta"><span class="dl-nom">{nom}</span>{dir && <span class="dl-dir">{dir}</span>}</span>
                  <Delta a={f.added || 0} r={f.removed || 0} />
                </div>
              )
            })}
          </div>
        )}
      </div>
    </aside>
  )
}

// Un archivo sin texto que comparar (binario, vacío) no admite comentarios por línea.
const sinTextoPlano = (f) => !!f.binary || !f.diff

// ---------- vista del archivo ----------
function Vista({ file, fi, analizado, color, reintenta, abiertos, abre, whyTpl, iconos, muestraLista, recuerdoSrc, uid, com, base, tx, vv }) {
  const [el, setEl] = useState(null)
  const [q, setQ] = useState('')
  const [mi, setMi] = useState(0)
  const [cur, setCur] = useState(-1)
  const [why, setWhy] = useState(null)
  const busca = useRef(null)
  const tWhy = useRef(0)
  const abortWhy = useRef(null)
  const diana = useRef({ i: -1, espera: false, teclado: false }) // la fila por la que se pregunta o cuyo motivo se enseña
  const ql = q.trim().toLowerCase()
  const visto = vv.puede && vv.es(file)
  const sinResolver = vv.sinResolver(file.path)
  const plegado = visto && vv.plegado(file.path)
  const [nuevo, setNuevo] = useState(null) // clave de la fila donde se escribe un hilo nuevo
  const [alt, setAlt] = useState({}) // clave -> alto real del bloque de comentarios de esa fila
  const [ancho, setAncho] = useState(0)

  // Hilos de este archivo, por clave de fila.
  const porClave = useMemo(() => {
    const m = new Map()
    for (const h of com.hilos) {
      if (h.path !== file.path) continue
      const k = (h.side === 'old' ? 'o' : 'n') + h.line
      if (!m.has(k)) m.set(k, [])
      m.get(k).push(h)
    }
    return m
  }, [com.hilos, file.path])

  const rows = useMemo(() => (analizado ? aplana(analizado.raw, abiertos, !!ql, (k) => !!k && (porClave.has(k) || k === nuevo)) : []), [analizado, abiertos, ql, porClave, nuevo])
  // Lo que cuelga de cada fila (si la hay) y dónde empieza cada una: las filas valen 24 px y los comentarios, lo que midan.
  const colgantes = useMemo(() => {
    const m = new Map()
    rows.forEach((r, i) => {
      const k = claveFila(r)
      if (k && (porClave.has(k) || k === nuevo)) m.set(i, { clave: k, hilos: porClave.get(k) || [], nuevo: k === nuevo, texto: r[0] === K.del ? null : r[3] })
    })
    return m
  }, [rows, porClave, nuevo])
  const offsets = useMemo(() => {
    const o = new Array(rows.length + 1)
    let y = 0
    for (let i = 0; i < rows.length; i++) {
      o[i] = y
      y += RH
      const w = colgantes.get(i)
      if (w) y += alt[w.clave] || 120
    }
    o[rows.length] = y
    return o
  }, [rows, colgantes, alt])
  const [a, b] = useVentanaVar(el, offsets)
  const altoReal = useCallback((clave, px) => setAlt((p) => (p[clave] === px ? p : { ...p, [clave]: px })), [])
  useEffect(() => {
    if (!el) return
    const mide = () => setAncho(Math.max(240, el.clientWidth))
    mide()
    const ro = new ResizeObserver(mide)
    ro.observe(el)
    return () => ro.disconnect()
  }, [el])
  const comenta = com.puede && !sinTextoPlano(file) ? (i) => setNuevo(claveFila(rows[i])) : null
  const coincidencias = useMemo(() => {
    if (!ql) return []
    const r = []
    for (let i = 0; i < rows.length; i++) if (rows[i][0] <= K.del && rows[i][3].toLowerCase().includes(ql)) r.push(i)
    return r
  }, [rows, ql])

  // Al cambiar de archivo: limpiar búsqueda y cursor, y recuperar el desplazamiento guardado.
  useLayoutEffect(() => {
    setQ(''); setMi(0); setCur(-1); ocultaWhy()
    if (el) { el.scrollTop = recuerdoSrc.scroll[fi] || 0; el.scrollLeft = 0 }
  }, [fi, el])
  useEffect(() => {
    if (!el) return
    // Con el ratón, al desplazar ya hay otra fila bajo el puntero; con el teclado el desplazamiento es del propio cursor.
    const guarda = () => {
      recuerdoSrc.scroll[fi] = el.scrollTop
      if (!diana.current.teclado || !diana.current.espera) ocultaWhy()
    }
    el.addEventListener('scroll', guarda, { passive: true })
    return () => el.removeEventListener('scroll', guarda)
  }, [el, fi])

  useEffect(() => {
    if (!ql || !coincidencias.length || !el) return
    const i = coincidencias[Math.min(mi, coincidencias.length - 1)]
    setCur(i)
    muestraFila(el, offsets[i], RH, true)
  }, [coincidencias, mi])

  // Ctrl/Cmd+F con el foco dentro del diff abre la búsqueda propia; «/» también.
  useEffect(() => {
    const f = (e) => {
      const dentro = el && (el.closest('.diff').contains(document.activeElement))
      const ctrlF = (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'f'
      const barra = e.key === '/' && atajosOn() && !e.ctrlKey && !e.metaKey && !e.altKey && !(e.target.closest && e.target.closest('input,textarea,select,[contenteditable]'))
      if ((ctrlF && dentro) || (barra && dentro)) {
        e.preventDefault()
        if (busca.current) { busca.current.focus(); busca.current.select() }
      }
    }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [el])

  // ----- motivo por línea (solo si el servidor dio data-why) -----
  const ocultaWhy = () => {
    clearTimeout(tWhy.current)
    abortWhy.current?.abort()
    diana.current = { i: -1, espera: false, teclado: false }
    setWhy(null)
  }
  const filaDom = (i) => el && el.querySelector(`.f[data-i="${i}"]`)
  // Se pregunta al detenerse en la fila. La que ya se preguntó no se repite (ni se vuelve a anunciar).
  const programaWhy = (i, teclado) => {
    const linea = lineaDe(rows[i])
    const c = consulta(whyTpl, file, linea)
    if (!c) return ocultaWhy()
    if (diana.current.i === i && !diana.current.espera) return
    ocultaWhy()
    diana.current = { i, espera: true, teclado }
    const n = numeroDe(rows[i])
    tWhy.current = setTimeout(async () => {
      diana.current.espera = false
      const ac = (abortWhy.current = new AbortController())
      let d
      try { d = await motivoDe(c, ac.signal) } catch { return }
      const fila = filaDom(i)
      if (!d || ac.signal.aborted || !fila) return
      const caja = el.parentElement.getBoundingClientRect(), r = fila.getBoundingClientRect()
      const abajo = r.bottom - caja.top + 6
      setWhy({ d, tipo: linea.tipo, n, top: abajo + 90 > caja.height ? Math.max(4, r.top - caja.top - 74) : abajo, left: Math.min(96, Math.max(8, caja.width - 480)) })
    }, 220)
  }
  // Puntero (no el dedo, que abre la hoja al tocar el número). Arrastrando se está seleccionando texto, y el botón de comentar
  // no se tapa.
  const sobre = (e) => {
    if (e.pointerType === 'touch') return
    const fila = !e.buttons && !e.target.closest('.cm-mas') && e.target.closest('.f')
    if (fila) programaWhy(+fila.dataset.i, false)
    else ocultaWhy()
  }

  // En pantallas táctiles o estrechas, tocar el número abre la hoja de autoría (la de la vista de archivo) sin tapar la línea.
  const abreAutoria = async (no, conTeclado) => {
    const i = +no.closest('.f').dataset.i
    const linea = lineaDe(rows[i])
    const c = consulta(whyTpl, file, linea)
    if (!c) return
    ocultaWhy()
    setCur(i)
    const n = numeroDe(rows[i]), caja = el, ac = new AbortController()
    const hoja = abreHoja(n, (devuelveFoco) => {
      ac.abort()
      caja.style.paddingBottom = ''
      if (!devuelveFoco) return
      // Si la fila se volvió a pintar, el número que se ve (en el teléfono solo hay uno).
      const destino = no.isConnected ? no : [...(filaDom(i)?.querySelectorAll('.no:not(:empty)') || [])].find((x) => x.offsetWidth)
      if (!destino) return caja.focus({ preventScroll: true })
      destino.tabIndex = -1
      destino.focus({ preventScroll: true })
    })
    const aparta = () => {
      const fila = filaDom(i)
      if (!fila) return
      const r = fila.getBoundingClientRect()
      let sobra = r.bottom + 8 - hoja.panel.getBoundingClientRect().top
      if (sobra <= 0) return
      caja.style.paddingBottom = `${hoja.panel.offsetHeight}px`
      // Primero dentro del diff, hasta que la fila llegue a su borde; el resto, la página.
      const dentro = Math.min(sobra, Math.max(0, r.top - caja.getBoundingClientRect().top))
      caja.scrollTop += dentro
      sobra -= dentro
      if (sobra > 0) document.getElementById('contenido')?.scrollBy(0, sobra)
    }
    const nota = notaHoja(hoja.panel, 'Buscando quién la escribió…')
    aparta()
    if (conTeclado) hoja.cerrar.focus({ preventScroll: true })
    let d
    try { d = await motivoDe(c, ac.signal) } catch { return }
    if (!hoja.panel.isConnected) return
    if (d) {
      nota.remove()
      pintaCambio(hoja.panel, d)
    } else nota.textContent = 'No pudimos saber quién escribió esta línea.'
    aparta()
    window.jighub?.anuncia?.(d ? dice(d, linea.tipo, n) : nota.textContent)
  }
  const toca = (e) => {
    const no = e.target.closest('.no')
    if (no && whyTpl && getComputedStyle(el).getPropertyValue('--autoria-al-tocar').trim()) abreAutoria(no, e.detail === 0)
  }
  // Las filas cambian de sitio (pliegues, comentarios): lo que se enseñaba ya no es de esa posición.
  useEffect(() => ocultaWhy(), [rows.length])
  useEffect(() => () => { clearTimeout(tWhy.current); abortWhy.current?.abort(); cierraHoja() }, [])
  // Esc quita la etiqueta sin mover el puntero ni el cursor (WCAG 1.4.13).
  useEffect(() => {
    if (!why) return
    const f = (e) => { if (e.key === 'Escape') setWhy(null) }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [why])

  const muevePuntero = (i) => {
    i = Math.max(0, Math.min(rows.length - 1, i))
    setCur(i)
    muestraFila(el, offsets[i], RH)
    // El cursor es solo visual: el lector necesita oír la línea.
    window.jighub?.anuncia?.(diceFila(rows[i]))
    programaWhy(i, true)
  }
  const tecla = (e) => {
    // Lo que se escribe o se pulsa en los comentarios (dentro de esta región) es suyo.
    if (e.ctrlKey || e.metaKey || e.altKey || e.target.closest('.cm-col')) return
    const pag = Math.max(1, Math.floor(el.clientHeight / RH) - 1)
    const ini = cur < 0 ? filaEn(offsets, el.scrollTop) : cur
    if (e.key === 'ArrowDown') (e.preventDefault(), muevePuntero(cur < 0 ? ini : ini + 1))
    else if (e.key === 'ArrowUp') (e.preventDefault(), muevePuntero(ini - 1))
    else if (e.key === 'PageDown') (e.preventDefault(), muevePuntero(ini + pag))
    else if (e.key === 'PageUp') (e.preventDefault(), muevePuntero(ini - pag))
    else if (((e.key === 'c' && atajosOn()) || (e.key === 'Enter' && e.target === el)) && comenta && cur >= 0 && claveFila(rows[cur])) (e.preventDefault(), comenta(cur))
    else if (e.key === 'Home') (e.preventDefault(), muevePuntero(0))
    else if (e.key === 'End') (e.preventDefault(), muevePuntero(rows.length - 1))
  }
  const teclaBusca = (e) => {
    if (e.key === 'Enter') {
      e.preventDefault()
      if (coincidencias.length) setMi((m) => (m + (e.shiftKey ? -1 : 1) + coincidencias.length) % coincidencias.length)
    } else if (e.key === 'Escape') {
      setQ('')
      e.stopPropagation()
      if (el) el.focus()
    }
  }
  const salta = (d) => coincidencias.length && setMi((m) => (m + d + coincidencias.length) % coincidencias.length)

  const [dir, nom] = partePath(file.path)
  const sinTexto = file.binary
    ? { t: 'Archivo binario', x: 'jighub no muestra su contenido. Cambió, pero no hay líneas que comparar.' }
    : file.gone
      ? { t: 'El diff no se puede mostrar', x: file.note }
    : !file.diff && file.truncated
      ? { t: 'Sin comparar línea a línea', x: file.note || 'El diff es demasiado grande para mostrarlo.' }
    : !file.diff
      ? { t: file.op === 'rename' ? 'Solo cambió el nombre' : file.op === 'add' ? 'Archivo vacío' : 'Sin cambios de contenido', x: file.op === 'rename' ? 'El contenido del archivo es el mismo que antes.' : '' }
      : null

  return (
    <section class="dv" aria-label={`Diff de ${file.path}`}>
      <div class="dv-barra">
        <button type="button" class="btn btn-pequeno dv-archivos" onClick={muestraLista}>
          <I n="list" iconos={iconos} />Archivos
        </button>
        <div class="dv-ruta" title={file.old_path ? `${file.old_path} → ${file.path}` : file.path}>
          {file.old_path ? <span>{file.old_path} →</span> : dir && <span>{dir}</span>}
          <b>{nom}</b>
        </div>
        <Delta a={file.added || 0} r={file.removed || 0} />
        {vv.puede && (
          <label class="dv-visto" title="Marcar como visto (v)">
            <input type="checkbox" checked={visto} onChange={(e) => vv.marca(file, e.currentTarget.checked)} />
            <span>Visto</span>
          </label>
        )}
        {!sinTexto && !plegado && (
          <div class="dv-busca" role="search">
            <I n="search" iconos={iconos} />
            <label class="sr" for={`dv-b-${uid}`}>Buscar en este archivo</label>
            <input id={`dv-b-${uid}`} ref={busca} type="search" placeholder="Buscar" value={q} autocomplete="off" spellcheck={false}
              onInput={(e) => { setQ(e.currentTarget.value); setMi(0) }} onKeyDown={teclaBusca} />
            {ql && (
              <span class="dv-cuenta" role="status">
                {coincidencias.length ? `${Math.min(mi, coincidencias.length - 1) + 1} de ${coincidencias.length}` : 'Sin resultados'}
                <button type="button" class="boton-icono" aria-label="Resultado anterior" onClick={() => salta(-1)}><I n="chevron-up" iconos={iconos} /></button>
                <button type="button" class="boton-icono" aria-label="Resultado siguiente" onClick={() => salta(1)}><I n="chevron-down" iconos={iconos} /></button>
              </span>
            )}
          </div>
        )}
      </div>
      {file.truncated && file.diff && (
        <p class="dv-aviso" role="status">
          <I n="triangle-alert" iconos={iconos} />
          <span>El servidor recortó este diff porque es muy grande. Ves solo la parte que llegó; el resto no se muestra.</span>
        </p>
      )}
      {file.aviso && (
        <p class="dv-aviso" role="status">
          <I n="triangle-alert" iconos={iconos} />
          <span>{file.aviso}</span>
        </p>
      )}
      {visto && sinResolver > 0 && (
        <p class="dv-aviso" role="status">
          <I n="message-square-plus" iconos={iconos} />
          <span>Marcado como visto, pero tiene {plural(sinResolver, 'comentario sin resolver', 'comentarios sin resolver')}: el diff sigue abierto.</span>
        </p>
      )}
      {plegado ? (
        <Estado icono="circle-check" titulo="Archivo visto" texto="Plegamos su diff. Sigue marcado como visto." iconos={iconos}
          accion={<button type="button" class="btn" onClick={() => vv.despliega(file.path)}>Mostrar el diff</button>} />
      ) : file.pending ? (
        file.falla != null ? (
          <Estado error icono="triangle-alert" titulo="No se pudo cargar este archivo" texto={textoError(file.falla)} iconos={iconos}
            accion={<button type="button" class="btn" onClick={reintenta}><I n="refresh-cw" iconos={iconos} />Reintentar</button>} />
        ) : (
          <div class="diff-cargando" role="status" aria-busy="true">
            <span class="sr">Cargando el archivo</span>
            {Array.from({ length: 14 }, (_, i) => <i key={i} />)}
          </div>
        )
      ) : sinTexto ? (
        <Estado icono={file.binary ? 'file' : 'info'} titulo={sinTexto.t} texto={sinTexto.x} iconos={iconos} />
      ) : (
        <div class="dv-scroll" ref={setEl} tabindex={0} role="region" aria-label={`Líneas de ${file.path}. Flechas arriba y abajo recorren las líneas${whyTpl ? ' y dicen quién escribió cada una' : ''}${comenta ? ' e Intro comenta la elegida' : ''}.`}
          data-why={whyTpl ? '' : undefined} onKeyDown={tecla} onPointerMove={sobre} onMouseLeave={ocultaWhy} onClick={toca}
          onBlur={(e) => e.target === el && ocultaWhy()}>
          <div class="dv-lienzo" style={{ '--w': `calc(${analizado.ancho}ch + 120px)`, height: offsets[rows.length] + 'px' }}>
            <div class="dv-ventana" style={{ transform: `translateY(${offsets[a]}px)` }}>
              {rows.slice(a, b).map((r, k) => {
                const i = a + k
                const w = colgantes.get(i)
                return (
                  <Fragment key={i}>
                    <Fila r={r} i={i} q={ql} cur={i === cur} iconos={iconos} activa={i === cur && !!ql} color={color}
                      comenta={comenta && claveFila(r) ? comenta : null}
                      abre={(inicio) => { abre(fi, inicio); if (el) el.focus() }} />
                    {w && <Colgante w={w} com={com} base={base} tx={tx} path={file.path} ancho={ancho} onAlto={altoReal} cierraNuevo={() => { setNuevo(null); el?.focus({ preventScroll: true }) }} />}
                  </Fragment>
                )
              })}
            </div>
          </div>
        </div>
      )}
      <div class="sr" role="status">{why ? dice(why.d, why.tipo, why.n) : ''}</div>
      {why && (
        <div class="dv-why" style={{ top: why.top + 'px', left: why.left + 'px' }} aria-hidden="true">
          <b>{sello(why.d)}</b>
          {why.d.agent && <span class="ag">{why.d.agent}</span>}
          {why.d.motive && <p>{why.d.motive}</p>}
        </div>
      )}
    </section>
  )
}
const motivoDe = recuerdaMotivos(pide)

// ---------- isla ----------
function Isla({ el }) {
  const src = el.dataset.src
  const tx = el.dataset.tx
  const whyTpl = el.dataset.why || ''
  const iconos = el.dataset.iconos || ''
  const base = el.dataset.comentarios || ''
  const [cs, pon, recarga] = useComentarios(base, tx)
  const [aviso, setAviso] = useState('')
  const com = useMemo(() => ({ ...cs, pon, recarga, iconos, avisa: setAviso }), [cs, pon, recarga, iconos])
  const uid = useRef(++contador).current
  const mem = useRef(null)
  if (!mem.current || mem.current.src !== src) {
    const previo = recuerdo.get(src)
    mem.current = previo || { src, sel: 0, scroll: {} }
    recuerdo.set(src, mem.current)
  }
  const m = mem.current
  const [estado, setEstado] = useState({ fase: 'cargando' })
  const [sel, setSel] = useState(m.sel)
  const [filtro, setFiltro] = useState('')
  const [abiertos, setAbiertos] = useState({})
  const [lista, setLista] = useState(false)
  // En estrecho la lista es una hoja sobre la vista: recibe el foco al abrirse y lo devuelve a «Archivos» al cerrarse.
  const diff = useRef(null)
  const habiaLista = useRef(false)
  useEffect(() => {
    if (lista) diff.current?.querySelector('.dl-lista')?.focus()
    else if (habiaLista.current) diff.current?.querySelector('.dv-archivos')?.focus()
    habiaLista.current = lista
  }, [lista])
  const cache = useRef(new Map())

  const carga = useCallback(() => {
    const ac = new AbortController()
    setEstado({ fase: 'cargando' })
    pide(src, ac.signal).then(
      (d) => {
        const files = Array.isArray(d && d.files) ? d.files : null
        if (!files) return setEstado({ fase: 'error', st: -1 })
        cache.current = new Map()
        setSel((s) => (s < files.length ? s : 0))
        setEstado({ fase: 'listo', d, files })
      },
      (e) => { if (!(e && e.name === 'AbortError')) setEstado({ fase: 'error', st: e && e.status != null ? e.status : 0 }) },
    )
    return () => ac.abort()
  }, [src])
  useEffect(carga, [carga])

  // En una propuesta, decir qué versión se pintó de verdad (solo con la pestaña a la vista): sin eso no se puede unir.
  useEffect(() => {
    const d = estado.fase === 'listo' && estado.d
    if (!d || !d.visto) return
    return alPintar(el, document, () => envia(d.visto, { version: d.version }).catch(() => {}))
  }, [estado.d])

  const files = estado.files || []
  const vis = useMemo(() => {
    const ts = filtro.toLowerCase().split(/\s+/).filter(Boolean)
    const r = []
    for (let i = 0; i < files.length; i++) {
      const p = files[i].path.toLowerCase()
      if (ts.every((t) => p.includes(t))) r.push(i)
    }
    return r
  }, [files, filtro])

  // En un cambio grande el texto de casi todos los archivos no viaja con la lista (pending): se pide al elegir cada uno.
  const [pideOtra, setPideOtra] = useState(0)
  const pendiente = estado.fase === 'listo' && files[sel] && files[sel].pending ? files[sel].path : ''
  useEffect(() => {
    if (!pendiente) return
    const ac = new AbortController()
    const pon = (cambios) => setEstado((e) => (e.fase !== 'listo' ? e : { ...e, files: e.files.map((f) => (f.path === pendiente ? { ...f, ...cambios } : f)) }))
    pon({ falla: null })
    pide(src + (src.includes('?') ? '&' : '?') + 'archivo=' + encodeURIComponent(pendiente), ac.signal).then(
      (d) => {
        const t = ((d && d.files) || []).find((f) => f.path === pendiente)
        if (!t) return pon({ falla: -1 })
        pon({ pending: false, diff: t.diff, truncated: t.truncated, binary: t.binary, gone: t.gone, aviso: t.aviso, note: t.note })
      },
      (e) => { if (!(e && e.name === 'AbortError')) pon({ falla: e && e.status != null ? e.status : 0 }) },
    )
    return () => ac.abort()
  }, [pendiente, src, pideOtra])

  const elige = useCallback((i) => { m.sel = i; setSel(i) }, [])
  // Si el filtro deja fuera el archivo elegido, se pasa al primero que coincide.
  useEffect(() => {
    if (vis.length && !vis.includes(sel)) elige(vis[0])
  }, [vis])
  // j/k: archivo siguiente o anterior, con el foco en cualquier parte que no sea un campo.
  useEffect(() => {
    const f = (e) => {
      if (e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || (e.key !== 'j' && e.key !== 'k') || !atajosOn()) return
      if (e.target.closest && e.target.closest('input,textarea,select,[contenteditable],dialog')) return
      if (!vis.length) return
      const p = Math.max(0, vis.indexOf(sel)) + (e.key === 'j' ? 1 : -1)
      elige(vis[Math.max(0, Math.min(vis.length - 1, p))])
    }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [vis, sel])

  const analizado = useMemo(() => {
    if (estado.fase !== 'listo' || !files[sel] || !files[sel].diff) return null
    if (!cache.current.has(sel)) cache.current.set(sel, analiza(files[sel].diff))
    return cache.current.get(sel)
  }, [estado, sel])

  // data-sintaxis lo pone el servidor si la instalación colorea los diffs: sin él no se pide nada.
  const color = useColor(src, el.dataset.sintaxis && estado.fase === 'listo' ? files[sel] : null)

  // ----- archivos vistos -----
  const [vs, setVs] = useVistos(base, tx)
  const [plegados, setPlegados] = useState({})
  const [anuncio, setAnuncio] = useState('')
  const es = (f) => !!f.hash && vs.vistos[f.path] === f.hash
  const nVistos = vs.puede ? files.reduce((n, f) => n + (es(f) ? 1 : 0), 0) : 0
  const sinResolver = (path) => com.hilos.reduce((n, h) => n + (h.path === path && !h.resolved ? 1 : 0), 0)
  const marca = async (f, v) => {
    if (!vs.puede || !f.hash || es(f) === v) return
    const antes = vs.vistos[f.path]
    const pon = (h) => setVs((p) => {
      const m = { ...p.vistos }
      if (h) m[f.path] = h
      else delete m[f.path]
      return { ...p, vistos: m }
    })
    const abiertas = sinResolver(f.path)
    pon(v ? f.hash : null)
    setPlegados((p) => {
      const m = { ...p }
      if (v && abiertas === 0) m[f.path] = true
      else delete m[f.path]
      return m
    })
    const n = nVistos + (v ? 1 : -1)
    setAnuncio(`${v ? 'Visto' : 'Sin ver'}: ${f.path}. ${n} de ${files.length} vistos.` + (v && abiertas ? ` Tiene ${plural(abiertas, 'comentario sin resolver', 'comentarios sin resolver')}; el diff sigue abierto.` : ''))
    try {
      await envia(`${base}/cambio/${tx}/visto`, { path: f.path, seen: v })
    } catch (e) {
      pon(antes || null)
      setPlegados((p) => { const m = { ...p }; delete m[f.path]; return m })
      setAviso(e.message)
      setAnuncio('')
    }
  }
  const vv = {
    puede: vs.puede, n: nVistos, es, marca, sinResolver,
    plegado: (path) => !!plegados[path],
    despliega: (path) => setPlegados((p) => { const m = { ...p }; delete m[path]; return m }),
  }
  // La pestaña Archivos lleva «3 de 23 vistos»: el servidor la pinta al cargar y la isla la mantiene al día.
  useEffect(() => {
    if (!vs.puede || !files.length) return
    const n = document.querySelector('nav.tabs a[href$="/archivos"] .tab-n')
    if (!n) return
    const i = n.textContent.indexOf(' · ')
    n.textContent = textoVistos(files.length, nVistos) + (i < 0 ? '' : n.textContent.slice(i))
  }, [vs.puede, nVistos, files.length])
  // v: marca o desmarca el archivo elegido; al marcarlo pasa al siguiente sin ver, salvo que tenga comentarios sin resolver.
  const ultimo = useRef(null)
  ultimo.current = { vis, sel, files, vv, elige }
  useEffect(() => {
    const f = (e) => {
      if (e.key !== 'v' || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || !atajosOn()) return
      if (e.target.closest && e.target.closest('input,textarea,select,[contenteditable],dialog')) return
      const { vis, sel, files, vv, elige } = ultimo.current
      const fl = files[sel]
      if (!vv.puede || !fl || !fl.hash) return
      e.preventDefault()
      const ya = vv.es(fl)
      vv.marca(fl, !ya)
      if (ya || vv.sinResolver(fl.path)) return
      const pos = vis.indexOf(sel)
      const sig = [...vis.slice(pos + 1), ...vis.slice(0, Math.max(0, pos))].find((i) => !vv.es(files[i]))
      if (sig !== undefined) elige(sig)
    }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [])

  if (estado.fase === 'cargando')
    return (
      <div class="diff plano" aria-busy="true">
        <div class="diff-cargando" role="status">
          <span class="sr">Cargando el diff</span>
          {Array.from({ length: 14 }, (_, i) => <i key={i} />)}
        </div>
      </div>
    )
  if (estado.fase === 'error')
    return (
      <div class="diff plano">
        <Estado error icono="triangle-alert" titulo="No se pudo cargar el diff" texto={textoError(estado.st)} iconos={iconos}
          accion={<button type="button" class="btn" onClick={carga}><I n="refresh-cw" iconos={iconos} />Reintentar</button>} />
      </div>
    )
  if (!files.length)
    return (
      <div class="diff plano">
        <Estado icono="file" titulo="Este cambio no tocó archivos de texto" texto="No hay líneas que comparar." iconos={iconos} />
      </div>
    )

  const d = estado.d
  const label = d.label || {}
  const a = typeof d.added === 'number' ? d.added : files.reduce((s, f) => s + (f.added || 0), 0)
  const r = typeof d.removed === 'number' ? d.removed : files.reduce((s, f) => s + (f.removed || 0), 0)
  const rango = label.rango || (tx ? '@' + tx : '')
  // Lo que jighub no puede enseñar línea a línea se dice arriba, antes de que nadie dé el cambio por revisado.
  const sinComparar = files.filter((f) => !f.diff && (f.truncated || f.gone)).length
  const resumen = (
    <>
      <b>{plural(files.length, 'archivo', 'archivos')}</b>
      {sinComparar > 0 && <b>{plural(sinComparar, 'archivo', 'archivos')} sin comparar</b>}
      <Delta a={a} r={r} />
      {rango && <span class="dl-rango">{rango}</span>}
    </>
  )
  const file = files[sel] || files[0]
  return (
    <div class="diff" ref={diff} data-lista={lista ? 'abierta' : undefined}>
      {aviso && <p class="cm-aviso" role="alert"><I n="triangle-alert" iconos={iconos} /><span>{aviso}</span><button type="button" class="boton-icono" aria-label="Cerrar el aviso" onClick={() => setAviso('')}><I n="x" iconos={iconos} /></button></p>}
      {cs.fallo && <p class="cm-aviso" role="alert"><I n="triangle-alert" iconos={iconos} /><span>{cs.fallo}</span><button type="button" class="btn btn-fantasma btn-pequeno" onClick={recarga}>Reintentar</button></p>}
      <div class="sr" role="status">{anuncio}</div>
      <PanelRevision com={com} base={base} tx={tx} />
      <Lista files={files} vis={vis} sel={sel} onSel={elige} filtro={filtro} setFiltro={setFiltro} resumen={resumen} uid={uid} iconos={iconos}
        cierra={() => setLista(false)} vv={vv} />
      <Vista key={sel} file={file} fi={sel} analizado={analizado} color={color} reintenta={() => setPideOtra((n) => n + 1)} abiertos={abiertos[sel] || []} whyTpl={whyTpl} iconos={iconos} uid={uid} com={com} base={base} tx={tx}
        recuerdoSrc={m} muestraLista={() => setLista(true)} vv={vv}
        abre={(fi, inicio) => setAbiertos((p) => ({ ...p, [fi]: [...(p[fi] || []), inicio] }))} />
    </div>
  )
}

export function montar(el) {
  desmontar(el)
  // La isla pinta en un hijo propio: si htmx reemplaza el contenido del host, el árbol viejo queda suelto y no estorba.
  const raiz = document.createElement('div')
  raiz.className = 'diff-raiz'
  el.replaceChildren(raiz)
  el._raiz = raiz
  render(<Isla el={el} />, raiz)
}

export function desmontar(el) {
  if (el._raiz) {
    render(null, el._raiz)
    el._raiz = null
  }
}
