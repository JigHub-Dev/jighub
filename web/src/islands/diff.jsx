// Isla del diff. El servidor pinta <div data-island="diff" data-src data-tx data-why data-iconos data-sintaxis>; esta isla pide data-src
// (JSON con los archivos y su diff unificado) y pinta una lista de archivos y el diff del elegido, virtualizado a filas de 24 px.
// En una ventana ancha el diff se puede ver en dos columnas (dos-columnas.js): son las mismas filas, emparejadas.
// «Ocultar espacios» (espacios.js) cambia las filas antes de pintarlas: lo que solo difiere en espacios sale sin cambios.
//
// Limitación conocida: como solo existen en el DOM las ~60 filas visibles, Ctrl+F del navegador solo encuentra esas.
// Con el foco dentro del diff, Ctrl/Cmd+F y «/» abren la búsqueda propia, que recorre todo el archivo.
import { render, Fragment } from 'preact'
import { useState, useEffect, useLayoutEffect, useMemo, useRef, useCallback } from 'preact/hooks'
import { Colgante, PanelRevision, useComentarios, envia, mudaBorrador, aMedias, Viejos, DelArchivo, archivoAMedias } from './comentarios.jsx'
import { alPintar } from '../js/visto.js'
import { trozos, entre } from '../js/color-diff.js'
import { parteOcultos, hayOcultos } from '../js/ocultos.js'
import { noCodigo, enCodigo } from '../js/no-codigo.js'
import { consulta, recuerdaMotivos, dice, sello } from '../js/motivo.js'
import { abreHoja, cierraHoja, pintaCambio, notaHoja } from '../js/hoja-autoria.js'
import { K, empareja, enColumna, admiteDos, leeModo, guardaModo } from '../js/dos-columnas.js'
import { sinEspacios, leeOcultar, guardaOcultar } from '../js/espacios.js'
import { salto } from '../js/saltos.js'
import { hilo, abiertos as hilosAbiertos } from '../js/hilos.js'
import { porCarpetas, filasDeArbol, filaDeRuta, teclaArbol, revela, leeCarpetas, guardaCarpetas, leePlegadas, guardaPlegadas } from '../js/carpetas.js'
import { porFila, parte } from '../js/palabras.js'
import { movidas } from '../js/movidas.js'
import { filtrar, pideResumen } from '../js/filtrar.js'
import { urlResumen, filaDeLinea, leeResumen, guardaResumen, porUrgencia } from '../js/resumen.js'
import { Resumen } from './resumen.jsx'
import { entero, traeLineas } from '../js/entero.js'
import { numeroLado, clavesDe, clavesDeRango, dentro, rango, siguiente, primeraPosible } from '../js/rango.js'
import { Imagenes } from './imagenes.jsx'
import { Celdas } from './celdas.jsx'
import { leeEnlace, hashDeEnlace } from '../js/enlace-linea.js'
import { tx, txn, cifra } from '../js/idioma.js'

const RH = 24 // alto de una fila del diff
// Atajos de una sola tecla: el diálogo de ayuda del shell los puede apagar (WCAG 2.1.4).
const atajosOn = () => !window.jighub || !window.jighub.atajos || window.jighub.atajos()
const LH = 32 // alto de un archivo en la lista
const LH_DEDO = 44 // en estrecho o con el dedo (diff.css)
const DEDO = '(max-width: 700px), (pointer: coarse)'
const SOBRA = 12 // filas extra arriba y abajo de la ventana visible
const PLEGAR_DESDE = 16 // una racha de contexto más larga se pliega
const PLEGAR_DEJA = 3 // líneas de contexto que se dejan a cada lado del pliegue
const TOPE_LINEA = 2000 // las líneas más largas se cortan al pintar
const ANCHA = '(min-width: 900px)' // por debajo no se ofrecen las dos columnas
const PASO_X = 80 // lo que desplazan Mayús+flecha las líneas largas en dos columnas

// Las filas que tienen autoría, con el nombre que les da motivo.js.
const CON_AUTOR = { [K.ctx]: 'ctx', [K.add]: 'add', [K.del]: 'del' }
// La plantilla de «ver archivo» con la ruta puesta.
const enRuta = (plantilla, ruta) => plantilla.replace('{path}', ruta.split('/').map(encodeURIComponent).join('/'))
const lineaDe = (r) => (r && CON_AUTOR[r[0]] ? { tipo: CON_AUTOR[r[0]], viejo: r[1], nuevo: r[2] } : null)
// El número de la fila que se ve en pantallas estrechas: el viejo solo en lo eliminado.
const numeroDe = (r) => (r[0] === K.del ? r[1] : r[2])
// En dos columnas, una línea sin cambios a la izquierda enseña su número viejo.
const numeroEn = (r, lado) => (lado === 'o' ? r[1] : numeroDe(r))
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
  if (st === 0) return tx('The server didn’t answer. Check your connection and retry.', 'No hubo respuesta del servidor. Revisa tu conexión y reintenta.')
  if (st === -1) return tx('The server’s response isn’t a valid diff. Retry; if it keeps happening, tell your team.', 'La respuesta del servidor no es un diff válido. Reintenta; si sigue igual, avisa al equipo.')
  if (st === 401) return tx('Your session expired. Sign in again and retry.', 'Tu sesión expiró. Entra de nuevo y reintenta.')
  if (st === 403) return tx('You don’t have permission to view this change.', 'No tienes permiso para ver este cambio.')
  if (st === 404) return tx('This change no longer exists, or its diff can’t be calculated yet.', 'Este cambio ya no existe o su diff todavía no se puede calcular.')
  if (st === 429) return tx('Too many requests in a row. Wait a few seconds and retry.', 'Demasiadas peticiones seguidas. Espera unos segundos y reintenta.')
  return tx(`The server failed (${st}). Retry in a few seconds.`, `El servidor falló (${st}). Reintenta en unos segundos.`)
}

// Lo que la persona marcó como visto en este cambio (GET vistos.json): ruta → hash del diff que vio. Solo hay casilla si el
// servidor dice canMark. Sin `url` no se pide: la comparación no lleva data-vistos porque no guarda lo visto.
function useVistos(url) {
  const [st, setSt] = useState({ puede: false, vistos: {} })
  useEffect(() => {
    if (!url) return
    const ac = new AbortController()
    pide(url, ac.signal).then(
      (d) => setSt({ puede: !!(d && d.canMark), vistos: (d && d.seen) || {} }),
      () => {},
    )
    return () => ac.abort()
  }, [url])
  return [st, setSt]
}

// El resumen de revisión (resumen.json) se pide solo cuando alguien lo quiere ver o filtra por «riesgo:», y una vez.
function useResumen(url, quiere) {
  const [st, setSt] = useState({})
  const pedir = quiere && !st.datos
  useEffect(() => {
    if (!pedir) return
    const ac = new AbortController()
    setSt({})
    pide(url, ac.signal).then(
      (d) => setSt({ datos: { ...d, porRuta: new Map(d.files.map((f) => [f.path, f])) } }),
      (e) => { if (e?.name !== 'AbortError') setSt({ fallo: textoError(e.status) }) },
    )
    return () => ac.abort()
  }, [url, pedir])
  return st
}

// data-mios: los archivos del cambio que CODEOWNERS da a quien mira.
function useMios(url) {
  const [mios, setMios] = useState(null)
  useEffect(() => {
    if (!url) return
    const ac = new AbortController()
    pide(url, ac.signal).then(
      (d) => setMios(new Set((d && d.paths) || [])),
      () => {},
    )
    return () => ac.abort()
  }, [url])
  return mios
}

// Misma forma que el contador que pinta el servidor en la pestaña (filesTabCount, internal/web/vistos.go).
const textoVistos = (total, vistos) => (vistos > 0 ? tx(`${vistos} of ${total} viewed`, `${vistos} de ${total} vistos`) : String(total))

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
      raw.push([K.meta, 0, 0, /no newline/i.test(t) ? tx('No newline at end of file', 'Sin salto de línea al final del archivo') : t.slice(2)])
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
    if (conHilo) for (let k = i; k < j && !hilos; k++) hilos = conHilo(raw[k])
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
// Una línea fuera del diff (r[5], entero.js) no se comenta ni se enlaza.
const claveFila = (r) => (r[5] ? null : r[0] === K.add || r[0] === K.ctx ? 'n' + r[2] : r[0] === K.del ? 'o' + r[1] : null)

// Lleva la fila que empieza en `top` px a la vista con el mínimo desplazamiento (o centrada si centra).
function muestraFila(el, top, alto, centra) {
  // Al saltar, el diff entero entra en la pantalla: en el teléfono la fila podía quedar por debajo del borde.
  if (centra) el.closest('.diff-marco')?.scrollIntoView({ block: 'nearest' })
  if (centra) el.scrollTop = Math.max(0, top - el.clientHeight / 2 + alto / 2)
  else if (top < el.scrollTop) el.scrollTop = top
  else if (top + alto > el.scrollTop + el.clientHeight) el.scrollTop = top + alto - el.clientHeight
}

function useAncha() {
  const [ancha, setAncha] = useState(() => window.matchMedia(ANCHA).matches)
  useEffect(() => {
    const m = window.matchMedia(ANCHA)
    const cambia = () => setAncha(m.matches)
    cambia()
    m.addEventListener('change', cambia)
    return () => m.removeEventListener('change', cambia)
  }, [])
  return ancha
}

// ---------- piezas ----------
const partePath = (p) => {
  const k = p.lastIndexOf('/')
  return k < 0 ? ['', p] : [p.slice(0, k + 1), p.slice(k + 1)]
}
const ICONO_OP = { add: 'file-plus', delete: 'file-minus', rename: 'arrow-right', modify: 'file' }
const textoOp = (op) =>
  op === 'add' ? tx('Added', 'Añadido') : op === 'delete' ? tx('Deleted', 'Eliminado') : op === 'rename' ? tx('Renamed', 'Renombrado') : op === 'modify' ? tx('Modified', 'Modificado') : ''

function Delta({ a, r }) {
  return (
    <span class="dl-delta">
      {a > 0 && <span class="mas">+{cifra(a)}</span>}
      {r > 0 && <span class="menos">−{cifra(r)}</span>}
    </span>
  )
}

// El texto de una línea: sus trozos de color, encima las coincidencias de la búsqueda y, por fuera, los enlaces de los nombres
// con definición que estén en código (`huecos`: los comentarios y cadenas de la línea).
// Lo que no se ve o le da la vuelta al texto se marca con su código, igual que en la vista de archivo (ocultos.js).
function ocul(t) {
  const ps = parteOcultos(t)
  if (ps.length === 1 && !ps[0][1]) return t
  return ps.map(([s, c]) => (c ? <span class="car-oculto" data-u={c} title={tx(`Hidden character ${c}`, `Carácter oculto ${c}`)}>{s}</span> : s))
}
// Una clase acabada en «+» es una palabra que cambió (palabras.js), además de su color.
const claseDe = (c) => (c.endsWith('+') ? (c.length > 1 ? `hl-${c.slice(0, -1)} dp` : 'dp') : 'hl-' + c)
const colorea = (ps) => ps.map(([t, c]) => (c ? <span class={claseDe(c)}>{ocul(t)}</span> : ocul(t)))
function marca(txt, partes, q, primera) {
  if (!q) return colorea(partes)
  const t = txt.toLowerCase(), out = []
  let desde = 0, pos
  while ((pos = t.indexOf(q, desde)) >= 0) {
    if (pos > desde) out.push(colorea(entre(partes, desde, pos)))
    out.push(<mark class={primera.act ? 'act' : undefined}>{colorea(entre(partes, pos, pos + q.length))}</mark>)
    primera.act = false
    desde = pos + q.length
  }
  if (!out.length) return colorea(partes)
  if (desde < txt.length) out.push(colorea(entre(partes, desde, txt.length)))
  return out
}
function pinta(txt, hl, q, activa, sim, huecos, cambiado) {
  const partes = cambiado ? parte(trozos(txt, hl), cambiado) : trozos(txt, hl)
  const primera = { act: activa }
  const codigo = enCodigo(huecos)
  const hallados = sim ? [...txt.matchAll(NOMBRE)].filter((m) => sim.nombres.has(m[0]) && codigo(m.index)) : []
  if (!hallados.length) return q || hl || cambiado ? marca(txt, partes, q, primera) : ocul(txt)
  const out = []
  let desde = 0
  const tramo = (a, b) => marca(txt.slice(a, b), entre(partes, a, b), q, primera)
  for (const m of hallados) {
    if (m.index > desde) out.push(tramo(desde, m.index))
    const fin = m.index + m[0].length
    // fuera del orden de tabulación: con el teclado se llega con «.» sobre la línea
    out.push(<a class="sim" tabindex={-1} href={sim.href(m[0])} data-sim-ruta={sim.ruta}>{tramo(m.index, fin)}</a>)
    desde = fin
  }
  if (desde < txt.length) out.push(tramo(desde, txt.length))
  return out
}
const NOMBRE = /[\p{L}_$][\p{L}\p{N}_$]*/gu

// Los nombres del archivo que se mira que tienen definición en el proyecto (`base` es la ruta de símbolos; sin ella no se
// pide). Si no llega, el diff se queda sin enlaces.
function useNombres(base, tx, file) {
  const guardados = useRef(new Map())
  const [, repinta] = useState(0)
  const clave = base && tx && file && file.diff && !file.binary ? file.path : ''
  useEffect(() => {
    if (!clave || guardados.current.has(tx + '\n' + clave)) return
    const ac = new AbortController()
    pide(`${base}/nombres?en=${encodeURIComponent('@' + tx)}&ruta=${encodeURIComponent(clave)}`, ac.signal).then(
      (d) => {
        if (!d || !Array.isArray(d.names) || !d.names.length) return
        guardados.current.set(tx + '\n' + clave, {
          nombres: new Set(d.names),
          lang: d.lang,
          ruta: clave,
          href: (n) => `${base}?q=${encodeURIComponent(n)}&en=${encodeURIComponent('@' + tx)}`,
        })
        repinta((n) => n + 1)
      },
      () => {},
    )
    return () => ac.abort()
  }, [base, tx, clave])
  return clave ? guardados.current.get(tx + '\n' + clave) : undefined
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

// Las líneas del archivo que los informes de análisis marcan, por número: lines = {c: clases, t: lo que se dice, r: posiciones en
// results}. Solo si el servidor dio
// data-analisis. Es un añadido: sin ello el diff se ve igual y no se avisa.
function useAnalisis(url, file) {
  const clave = url && !file.binary ? `${url}?archivo=${encodeURIComponent(file.path)}` : ''
  const [d, setD] = useState(null)
  useEffect(() => {
    if (!clave) return
    const ac = new AbortController()
    pide(clave, ac.signal).then((j) => setD({ clave, lines: (j && j.lines) || {}, results: (j && j.results) || [] }), () => {})
    return () => ac.abort()
  }, [clave])
  return d && d.clave === clave ? d : null
}

// Los resultados de análisis de una línea, colgados bajo ella. Todo viene del informe: va como texto, nunca como HTML.
function Anotacion({ w, ancho, onAlto }) {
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
  return (
    <div class="an-nota" ref={ref} role="note" aria-label={tx(`Analysis results on line ${w.clave.slice(1)}`, `Resultados de análisis en la línea ${w.clave.slice(1)}`)} style={{ width: ancho ? ancho + 'px' : undefined }}>
      {w.res.map((r, n) => (
        <p key={n}>
          <strong class={r.tone}>{r.severity}</strong> · {r.tool}{r.rule && ` · ${r.rule}`}: {r.message}
        </p>
      ))}
    </div>
  )
}

// Lo que se dice de las líneas añadidas, para no tener que buscarlas. Vacío si ningún informe habla de ellas.
function resumenAnalisis(an, raw) {
  let sin = 0, res = 0, cub = 0
  for (const r of raw) {
    const m = r[0] === K.add && an[r[2]]
    if (!m) continue
    if (m.c.includes('an-sin-cubrir')) sin++
    if (m.c.includes('an-cubierta')) cub++
    if (m.c.includes('an-res')) res++
  }
  const partes = []
  if (sin) partes.push(txn(sin, ['%s not covered by tests', '%s not covered by tests'], ['%s sin cubrir por las pruebas', '%s sin cubrir por las pruebas']))
  if (res) partes.push(txn(res, ['%s with analysis results', '%s with analysis results'], ['%s con resultados de análisis', '%s con resultados de análisis']))
  const lista = partes.join(tx(' and ', ' y '))
  if (partes.length) return tx(`Added lines: ${lista}.`, `Líneas añadidas: ${lista}.`)
  return cub ? tx('Added lines: the ones the tests measure are covered.', 'Líneas añadidas: las que miden las pruebas están cubiertas.') : ''
}

// El número de una línea con su marca: el color no va solo, y lo mismo se oye y sale al apuntar.
const Numero = ({ n, m }) =>
  m ? (
    <span class="no an" title={m.t}>{n}<span class="sr">, {m.t}</span></span>
  ) : (
    <span class="no">{n}</span>
  )

// marcas: « marca» (líneas de un rango comentado) y « elegida» (el rango que se está eligiendo). an: lo que dice el análisis.
function Fila({ r, i, q, cur, activa, abre, iconos, comenta, color, sim, huecos, marcas, an, palabras }) {
  const k = r[0]
  const saltadas = r[4]
  if (k === K.hunk)
    return (
      <div class="hk">
        <span>
          {tx(`Line ${r[2]}`, `Línea ${r[2]}`)}
          {saltadas > 0 && txn(saltadas, [', after %s unchanged line', ', after %s unchanged lines'], [', tras %s línea sin cambios', ', tras %s líneas sin cambios'])}
        </span>
        {r[3] && <span class="sec">{r[3]}</span>}
      </div>
    )
  const plegadas = r[2]
  if (k === K.pliegue)
    return (
      <button type="button" class="pl" onClick={() => abre(r[1])}>
        <span><I n="chevrons-up-down" iconos={iconos} />{txn(plegadas, ['Show %s unchanged line', 'Show %s unchanged lines'], ['Mostrar %s línea sin cambios', 'Mostrar %s líneas sin cambios'])}</span>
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
  const m = an && k !== K.del ? an[r[2]] : null // los informes hablan del archivo como queda
  return (
    <div class={clase + (cur ? ' cur' : '') + (marcas || '') + (m ? ' ' + m.c : '')} data-i={i} data-linea={k === K.del ? r[1] : r[2]}>
      <span class="g">
        {comenta && (
          <button type="button" class="cm-mas" tabindex={-1} aria-label={tx(`Comment on line ${k === K.del ? r[1] : r[2]}`, `Comentar la línea ${k === K.del ? r[1] : r[2]}`)} title={tx('Comment on this line (drag for several)', 'Comentar esta línea (arrastra para varias)')} onClick={(e) => !e.shiftKey && comenta(i)}>
            <I n="message-square-plus" iconos={iconos} />
          </button>
        )}
        <span class="no">{r[1] || ''}</span>
        <Numero n={r[2] || ''} m={m} />
        <span class="sg">{k === K.add ? '+' : k === K.del ? '−' : ''}</span>
      </span>
      <span class="c">{pinta(r[3], color && color[r[4]], q, activa, sim, huecos && huecos[r[4]], palabras && palabras(r))}</span>
    </div>
  )
}

// Media fila en dos columnas: la línea en su lado («o» antes, «n» después), o el hueco si ahí no hay ninguna. Se comenta en el
// lado donde se guarda el hilo: lo quitado a la izquierda; lo añadido y lo que no cambió, a la derecha.
function Celda({ r, i, lado, q, cur, activa, iconos, comenta, color, sim, huecos, marcas, an, palabras }) {
  if (!r) return <div class="hueco" data-lado={lado} aria-hidden="true" />
  const k = r[0]
  if (k === K.meta)
    return (
      <div class="f f-meta" data-i={i} data-lado={lado}>
        <span class="g"><span class="no" /><span class="sg" /></span>
        <span class="c">{r[3]}</span>
      </div>
    )
  const clase = k === K.add ? 'f f-add' : k === K.del ? 'f f-del' : 'f f-ctx'
  const no = lado === 'o' ? r[1] : r[2]
  const m = an && lado === 'n' ? an[no] : null
  return (
    <div class={clase + (cur ? ' cur' : '') + (marcas || '') + (m ? ' ' + m.c : '')} data-i={i} data-lado={lado} data-linea={no}>
      <span class="g">
        {comenta && (k !== K.ctx || lado === 'n') && (
          <button type="button" class="cm-mas" tabindex={-1} aria-label={tx(`Comment on line ${no}`, `Comentar la línea ${no}`)} title={tx('Comment on this line (drag for several)', 'Comentar esta línea (arrastra para varias)')} onClick={(e) => !e.shiftKey && comenta(i)}>
            <I n="message-square-plus" iconos={iconos} />
          </button>
        )}
        <Numero n={no} m={m} />
        <span class="sg">{k === K.add ? '+' : k === K.del ? '−' : ''}</span>
      </span>
      <span class="c"><span class="tx">{pinta(r[3], color && color[r[4]], q, activa, sim, huecos && huecos[r[4]], palabras && palabras(r))}</span></span>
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
function diceFila(r, lado) {
  const [k] = r
  if (k === K.hunk) return r[3] ? tx(`Block from line ${r[2]}: ${r[3]}`, `Bloque desde la línea ${r[2]}: ${r[3]}`) : tx(`Block from line ${r[2]}`, `Bloque desde la línea ${r[2]}`)
  const plegadas = r[2]
  if (k === K.pliegue) return txn(plegadas, ['%s unchanged line, folded', '%s unchanged lines, folded'], ['%s línea sin cambios, plegadas', '%s líneas sin cambios, plegadas'])
  if (k === K.meta) return r[3]
  const [tipo, n] = k === K.add ? [tx('Added', 'Añadida'), r[2]] : k === K.del ? [tx('Deleted', 'Eliminada'), r[1]] : [tx('Context', 'Contexto'), numeroEn(r, lado)]
  const texto = r[3].trim() || tx('blank', 'en blanco')
  return tx(`${tipo}, line ${n}: ${texto}`, `${tipo}, línea ${n}: ${texto}`)
}

// ---------- lista de archivos ----------
function Lista({ files, vis, sel, onSel, filtro, setFiltro, resumen, uid, iconos, cierra, vv, mios, orden, carpetas }) {
  const [el, setEl] = useState(null)
  const lh = window.matchMedia(DEDO).matches ? LH_DEDO : LH
  // Con «Por carpetas» la lista es un árbol (carpetas.js) y el cursor también para en las carpetas.
  const enArbol = carpetas.puesto
  const filas = useMemo(() => (enArbol ? filasDeArbol(vis, files, carpetas.plegadas) : vis.map((fi) => ({ fi }))), [vis, files, enArbol, carpetas.plegadas])
  const [a, b] = useVentana(el, filas.length, lh)
  const [foco, setFoco] = useState(null) // la carpeta con el cursor; null: está en el archivo elegido
  useEffect(() => setFoco(null), [sel])
  const enCarpeta = enArbol && foco !== null ? filas.findIndex((x) => x.dir === foco) : -1
  const pos = enCarpeta >= 0 ? enCarpeta : files[sel] ? filaDeRuta(filas, files, files[sel].path) : -1
  const idFila = (x) => (x.fi === undefined ? `dl-${uid}-d-${encodeURIComponent(x.dir)}` : `dl-${uid}-${x.fi}`)
  useEffect(() => {
    if (el && pos >= 0) muestraFila(el, pos * lh, lh)
  }, [el, pos])
  const alterna = (dir) => {
    setFoco(dir)
    carpetas.alterna(dir)
  }
  const tecla = (e) => {
    const hace = teclaArbol(filas, pos, e.key)
    if (!hace) return
    e.preventDefault()
    if (hace.abre) return cierra()
    if (hace.alterna !== undefined) return alterna(hace.alterna)
    const x = filas[hace.ir]
    if (x.fi === undefined) return setFoco(x.dir)
    setFoco(null)
    onSel(x.fi)
  }
  return (
    <aside class="dl" aria-label={tx('Files in this change', 'Archivos del cambio')} onKeyDown={(e) => e.key === 'Escape' && !(e.isComposing || e.keyCode === 229) && cierra()}>
      <div class="dl-cab">
        <div class="dl-titulo">{resumen}{vv.puede && <span class="dl-vistos">{tx(`${vv.n} of ${files.length} viewed`, `${vv.n} de ${files.length} vistos`)}</span>}<button type="button" class="boton-icono dl-cerrar" aria-label={tx('Close the file list', 'Cerrar la lista de archivos')} onClick={cierra}><I n="x" iconos={iconos} /></button></div>
        <div class="dl-filtro">
          <I n="search" iconos={iconos} />
          <label class="sr" for={`dl-f-${uid}`}>{tx('Filter files', 'Filtrar archivos')}</label>
          <input id={`dl-f-${uid}`} type="search" placeholder={tx('Filter files', 'Filtrar archivos')} value={filtro} autocomplete="off" spellcheck={false} title={tx('Part of the path, ext:go, is:new, is:test, is:generated, is:unviewed, risk:no-tests, owner:@team; with - in front, the opposite', 'Parte de la ruta, ext:go, es:nuevo, es:prueba, es:generado, es:sin-ver, riesgo:sin-pruebas, dueño:@equipo; con - delante, lo contrario')}
            onInput={(e) => setFiltro(e.currentTarget.value)}
            onKeyDown={(e) => { if (e.key === 'ArrowDown' && el) { e.preventDefault(); el.focus() } }} />
        </div>
        {mios && (
          <label class="dl-mios">
            <input type="checkbox" checked={mios.solo} onChange={(e) => mios.pon(e.currentTarget.checked)} />
            {tx(`Only yours (${mios.n} of ${files.length})`, `Solo los tuyos (${mios.n} de ${files.length})`)}
          </label>
        )}
        {files.length > 1 && (
          <label class="dl-mios">
            <input type="checkbox" checked={carpetas.puesto} onChange={(e) => carpetas.pon(e.currentTarget.checked)} />
            {tx('By folder', 'Por carpetas')}
          </label>
        )}
        {orden && files.length > 1 && (
          <label class="dl-mios" title={tx('Protected zones, untested code, and removed or changed signatures go first; generated files go last', 'Zonas protegidas, código sin pruebas y lo que quita o cambia firmas, arriba; lo generado, abajo')}>
            <input type="checkbox" checked={orden.puesto} onChange={(e) => orden.pon(e.currentTarget.checked)} />
            {tx('Risky changes first', 'Primero lo delicado')}{orden.puesto && orden.fallo ? tx(': couldn’t sort', ': no se pudo ordenar') : ''}
          </label>
        )}
      </div>
      <div class="dl-lista" ref={setEl} role={enArbol ? 'tree' : 'listbox'} tabindex={0} aria-label={tx('Files', 'Archivos')}
        aria-activedescendant={pos >= 0 ? idFila(filas[pos]) : undefined} onKeyDown={tecla}>
        {vis.length === 0 ? (
          <p class="dl-nada" role="status">{filtro ? tx(`No files match “${filtro}”.`, `Ningún archivo coincide con «${filtro}».`) : tx('No files.', 'Sin archivos.')}</p>
        ) : (
          <div class="dl-lienzo" style={{ height: filas.length * lh + 'px' }}>
            {filas.slice(a, b).map((x, k) => {
              const estilo = { top: (a + k) * lh + 'px', '--n': Math.min(x.nivel || 0, 8) }
              const nivel = enArbol ? x.nivel + 1 : undefined
              if (x.fi === undefined)
                return (
                  <div key={x.dir} id={idFila(x)} class="dl-carpeta" role="treeitem" aria-level={nivel} aria-expanded={x.abierta}
                    data-cursor={a + k === pos ? '' : undefined} style={estilo} title={x.dir} onClick={() => alterna(x.dir)}>
                    <I n={x.abierta ? 'chevron-down' : 'chevron-right'} iconos={iconos} />
                    <span class="sr">{tx('Folder ', 'Carpeta ')}</span><span>{x.nom}</span> {x.n}
                  </div>
                )
              const fi = x.fi
              const f = files[fi]
              const [dir, nom] = partePath(f.path)
              const visto = vv.puede && vv.es(f)
              return (
                <div key={fi} id={idFila(x)} class="dl-item" role={enArbol ? 'treeitem' : 'option'} aria-level={nivel} data-op={f.op} data-visto={visto ? 'si' : undefined} aria-selected={fi === sel}
                  style={estilo} title={f.old_path ? `${f.old_path} → ${f.path}` : f.path}
                  onClick={() => { setFoco(null); onSel(fi); cierra() }}>
                  {vv.puede && (
                    <input type="checkbox" class="dl-visto" tabindex={-1} checked={visto} aria-label={tx(`Mark ${f.path} as viewed`, `Marcar ${f.path} como visto`)}
                      onClick={(e) => e.stopPropagation()} onChange={(e) => vv.marca(f, e.currentTarget.checked)} />
                  )}
                  <I n={ICONO_OP[f.op] || 'file'} iconos={iconos} />
                  <span class="sr">{visto ? tx('Viewed. ', 'Visto. ') : ''}{textoOp(f.op)}:</span>
                  <span class="dl-ruta"><span class="dl-nom">{nom}</span>{dir && <span class={carpetas.puesto ? 'sr' : 'dl-dir'}>{dir}</span>}</span>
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
function Vista({ ver, verAntes, deshacer, traer, file, fi, analizado, color, reintenta, abiertos, abre, whyTpl, iconos, muestraLista, recuerdoSrc, uid, com, base, tx: numero, vv, simbolos, modo, ponModo, ocultar, ponOcultar, todo, enlace, enlaceHecho, analisis, irA, otroArchivo, resumen, aHilo, hilos }) {
  const ancha = useAncha()
  const informe = useAnalisis(analisis, file)
  const an = informe && informe.lines
  const dichoAn = useMemo(() => (an && analizado ? resumenAnalisis(an, analizado.raw) : ''), [an, analizado])
  const sim = useNombres(simbolos, numero, file)
  const huecos = useMemo(() => (sim ? noCodigo(file.diff, sim.lang) : null), [sim, file.diff])
  const [el, setEl] = useState(null)
  const [q, setQ] = useState('')
  const [mi, setMi] = useState(0)
  const [cur, setCur] = useState(-1) // índice en `rows`, se pinte en una columna o en dos
  const [lado, setLado] = useState('n') // en dos columnas, la columna del cursor
  const [why, setWhy] = useState(null)
  const ancla = useRef(-1) // la fila de arriba al cambiar de diseño, para no perder el sitio
  const busca = useRef(null)
  const raros = useMemo(() => hayOcultos(file.diff), [file.diff])
  const tWhy = useRef(0)
  const abortWhy = useRef(null)
  const diana = useRef({ i: -1, lado: undefined, espera: false, teclado: false }) // la línea por la que se pregunta o cuyo motivo se enseña
  const ql = q.trim().toLowerCase()
  const visto = vv.puede && vv.es(file)
  const sinResolver = vv.sinResolver(file.path)
  const vistoPlegado = visto && vv.plegado(file.path)
  // Un archivo que escribe una herramienta y cambia mucho llega plegado, salvo que tenga hilos o el enlace señale sus líneas.
  const [abiertoGen, setAbiertoGen] = useState(null)
  const recogido = !!file.generated && file.added + file.removed > 50 && abiertoGen !== file.path && !enlace && !com.hilos.some((h) => h.path === file.path)
  useEffect(() => { if (enlace) setAbiertoGen(file.path) }, [enlace, file.path])
  const plegado = vistoPlegado || recogido
  const [nuevo, setNuevo] = useState(null) // hilo que se escribe: {clave de su última fila, desde: su primera línea}
  // Hilos sobre el archivo entero (sin línea), y el que se escribe: 'abre', 'repuesto' (un borrador que volvió) o nada.
  const delArchivo = useMemo(() => com.hilos.filter((h) => h.path === file.path && h.line === 0 && !h.outdated), [com.hilos, file.path])
  const [escribeArchivo, setEscribeArchivo] = useState(() => (archivoAMedias(base, numero, file.path) ? 'repuesto' : null))
  const cajaArchivo = useRef(null)
  const botonArchivo = useRef(null)
  const [sel, setSel] = useState(null) // rango que se está eligiendo: {lado, desde, hasta}
  const origen = useRef(null) // desde dónde se extiende el rango: {r: fila, columna}
  const arrastre = useRef(null) // arrastrando por la numeración
  const suelta = useRef(null)
  const seguir = useRef(null) // fila a la que va el cursor cuando las filas se hayan vuelto a pintar
  const [alt, setAlt] = useState({}) // clave -> alto real del bloque de comentarios de esa fila
  const [ancho, setAncho] = useState(0)

  // Hilos de este archivo, por clave de fila.
  const porClave = useMemo(() => {
    const m = new Map()
    for (const h of com.hilos) {
      if (h.path !== file.path || h.outdated || h.cell || !h.line) continue // los de celdas y los del archivo entero van aparte
      const k = (h.side === 'old' ? 'o' : 'n') + h.line
      if (!m.has(k)) m.set(k, [])
      m.get(k).push(h)
    }
    return m
  }, [com.hilos, file.path])

  // Las líneas de los rangos ya comentados y las del que se está eligiendo o comentando.
  const marcadas = useMemo(() => {
    const s = new Set()
    for (const hs of porClave.values())
      for (const h of hs) if (h.start > 0 && h.start < h.line) for (const k of clavesDeRango({ lado: h.side === 'old' ? 'o' : 'n', desde: h.start, hasta: h.line })) s.add(k)
    return s
  }, [porClave])
  const elegidas = useMemo(() => {
    const hasta = nuevo ? +nuevo.clave.slice(1) : 0
    const rg = sel || (nuevo && nuevo.desde < hasta ? { lado: nuevo.clave[0], desde: nuevo.desde, hasta } : null)
    return new Set(clavesDeRango(rg))
  }, [sel, nuevo])

  // Con una búsqueda activa no se pliega nada, y elegir líneas no rehace las filas (llevaría la vista a la coincidencia).
  const rows = useMemo(() => (analizado ? aplana(analizado.raw, abiertos, !!ql, (r) => clavesDe(r).some((k) => porClave.has(k) || marcadas.has(k) || elegidas.has(k) || k === nuevo?.clave)) : []), [analizado, abiertos, ql, porClave, nuevo, ql ? null : elegidas])
  const movida = useMemo(() => (analizado ? movidas(analizado.raw) : new Set()), [analizado])
  // Lo movido va entero en su color: compararlo palabra a palabra con la línea de al lado no dice nada.
  const palabras = useMemo(() => {
    const de = analizado ? porFila(analizado.raw) : null
    return de && ((r) => (movida.has(r) ? null : de(r)))
  }, [analizado, movida])
  // Lo que cuelga de cada fila (si la hay) y dónde empieza cada una: las filas valen 24 px y los comentarios, lo que midan.
  // Cada fila puede llevar lo de su lado de antes (o) y lo del de después (n).
  const colgantes = useMemo(() => {
    const m = new Map()
    rows.forEach((r, i) => {
      for (const k of clavesDe(r)) {
        const esNuevo = k === nuevo?.clave
        if (!porClave.has(k) && !esNuevo) continue
        const lado = k[0]
        const w = { clave: k, hilos: porClave.get(k) || [], nuevo: esNuevo, texto: r[0] === K.del ? null : r[3] }
        if (esNuevo) {
          w.repuesto = nuevo.repuesto
          w.desde = nuevo.desde
          w.min = primeraPosible(analizado.raw, r, lado)
          if (lado === 'n') w.texto = analizado.raw.filter((x) => dentro({ lado, desde: w.desde, hasta: +k.slice(1) }, x)).map((x) => x[3]).join('\n')
          else w.texto = null
        }
        m.set(i, { ...m.get(i), [lado]: w })
      }
    })
    // Cada resultado de análisis (a) se dice una vez, bajo la primera línea suya que se ve como queda.
    if (informe) {
      const dichos = new Set()
      rows.forEach((r, i) => {
        const linea = r[0] === K.add || r[0] === K.ctx ? informe.lines[r[2]] : null
        const ids = linea?.r?.filter((x) => !dichos.has(x))
        if (!ids?.length) return
        ids.forEach((x) => dichos.add(x))
        m.set(i, { ...m.get(i), a: { clave: 'a' + r[2], res: ids.map((x) => informe.results[x]).filter(Boolean) } })
      })
    }
    return m
  }, [rows, porClave, nuevo, informe])
  // Imagen, sin texto, plegado o sin cargar: no hay líneas que poner en columnas.
  const conLineas = !!file.diff && !file.binary && !file.gone && !file.pending
  // Una imagen se compara como imagen (imagenes.jsx). Un SVG además es texto: se puede ver su diff, y si ya tiene comentarios en
  // alguna línea se abre por ahí.
  const conCodigo = !!file.image && /\.svg$/i.test(file.path) && !file.binary && !!(file.diff || file.pending)
  const [eligeCodigo, setEligeCodigo] = useState(null)
  const verCodigo = conCodigo && (eligeCodigo ?? porClave.size > 0)
  const comoImagen = !!file.image && !verCodigo
  // Un CSV o un cuaderno se comparan por celdas (celdas.jsx). El diff de líneas sigue a un clic, y por él se abre si el enlace
  // señala líneas o ya hay comentarios en ellas. Solo renombrado no tiene nada que comparar.
  const conCeldas = !!file.cells && !file.gone && !(file.op === 'rename' && !file.added && !file.removed)
  const conTexto = !file.binary && !!(file.diff || file.pending)
  const [eligeLineas, setEligeLineas] = useState(null)
  // Un markdown se abre por líneas; su vista pintada (por bloques) se pide.
  const documento = file.cells === 'documento'
  const comoCeldas = conCeldas && !(conTexto && (eligeLineas ?? (documento || porClave.size > 0 || marcadas.size > 0)))
  const sinLineas = comoImagen || comoCeldas
  const ofreceDos = ancha && conLineas && !plegado && !sinLineas && admiteDos(file)
  const dos = ofreceDos && modo === 'dos'
  const pareja = useMemo(() => (dos ? empareja(rows) : null), [rows, dos])
  // Lo que se pinta y se desplaza son filas visuales: en unificado, las de `rows`; en dos columnas, sus pares.
  const total = pareja ? pareja.pares.length : rows.length
  const visual = (i) => (pareja ? pareja.de[i] : i)
  const logica = (v, columna) => (pareja ? enColumna(pareja.pares[v], columna) : v)
  const offsets = useMemo(() => {
    const o = new Array(total + 1)
    const mide = (w) => (w ? alt[w.clave] || 120 : 0)
    // En unificado, lo de los dos lados de una fila va apilado; en dos columnas, cada uno en la suya.
    const alto = (i) => {
      const w = i >= 0 ? colgantes.get(i) : undefined
      return w ? mide(w.a) + mide(w.o) + mide(w.n) : 0
    }
    const altoEn = (i, columna) => mide(i >= 0 ? colgantes.get(i)?.[columna] : undefined)
    let y = 0
    for (let v = 0; v < total; v++) {
      o[v] = y
      if (!pareja) y += RH + alto(v)
      else {
        const [izq, der] = pareja.pares[v]
        y += RH + altoEn(der, 'a') + Math.max(altoEn(izq, 'o'), altoEn(der, 'n'))
      }
    }
    o[total] = y
    return o
  }, [total, pareja, colgantes, alt])
  const [a, b] = useVentanaVar(el, offsets)
  const desde = Math.min(a, total)
  const cambiaModo = (m) => {
    ancla.current = el && total ? logica(Math.min(total - 1, filaEn(offsets, el.scrollTop)), lado) : -1
    ponModo(m)
  }
  useLayoutEffect(() => {
    const i = ancla.current
    ancla.current = -1
    if (el && i >= 0) el.scrollTop = offsets[visual(i)]
  }, [dos])
  // En dos columnas los números no se mueven: el desplazamiento horizontal corre el texto de las dos a la vez (diff.css).
  useLayoutEffect(() => {
    if (!el || !dos) return
    const corre = () => el.style.setProperty('--dx', el.scrollLeft + 'px')
    corre()
    el.addEventListener('scroll', corre, { passive: true })
    return () => {
      el.removeEventListener('scroll', corre)
      el.style.removeProperty('--dx')
      delete el.dataset.sel
    }
  }, [el, dos])
  // d: cambia entre unificado y dos columnas, donde se ofrece el conmutador.
  useEffect(() => {
    if (!ofreceDos) return
    const f = (e) => {
      if (e.key !== 'd' || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || !atajosOn()) return
      if (e.target.closest && e.target.closest('input,textarea,select,[contenteditable],dialog')) return
      e.preventDefault()
      cambiaModo(dos ? 'uni' : 'dos')
      window.jighub?.anuncia?.(dos ? tx('Unified diff', 'Diff unificado') : tx('Split diff', 'Diff en dos columnas'))
    }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  })
  const altoReal = useCallback((clave, px) => setAlt((p) => (p[clave] === px ? p : { ...p, [clave]: px })), [])
  useEffect(() => {
    if (!el) return
    const mide = () => setAncho(Math.max(240, el.clientWidth))
    mide()
    const ro = new ResizeObserver(mide)
    ro.observe(el)
    return () => ro.disconnect()
  }, [el])
  // Abre el formulario bajo la última línea del rango; si ya había otro abierto, lo escrito se muda con él.
  const abreForm = (rg) => {
    if (!rg) return
    const clave = rg.lado + rg.hasta
    if (nuevo && nuevo.clave !== clave) mudaBorrador(base, numero, file.path, nuevo.clave, clave)
    setNuevo({ clave, desde: rg.desde })
    setSel(null)
  }
  const puede = com.puede && !sinTextoPlano(file)
  // Un comentario a medias (de antes de recargar o de cambiar de archivo) vuelve a abrirse, sin robar el foco.
  const repuesto = useRef(false)
  useEffect(() => {
    if (repuesto.current || !puede || !analizado) return
    repuesto.current = true
    const m = aMedias(base, numero, file.path)
    if (m) setNuevo((n) => n || { ...m, repuesto: true })
  }, [puede, analizado])
  const comenta = puede ? (i) => {
    const r = rows[i]
    if (dentro(sel, r)) return abreForm(sel)
    const clave = claveFila(r)
    origen.current = { r, columna: dos ? clave[0] : undefined }
    setSel(null)
    setNuevo({ clave, desde: +clave.slice(1) })
  } : null

  // ----- elegir un rango: arrastrando por la numeración, con Mayús+clic o con Mayús+flechas -----
  const celdaDe = (t) => {
    const f = t && t.closest ? t.closest('.f[data-i]') : null
    if (!f || !el.contains(f)) return null
    const i = +f.dataset.i, r = rows[i]
    return r && r[0] <= K.del ? { i, r, columna: dos ? f.dataset.lado : undefined } : null
  }
  // Arrastrando en una columna y pasando a la otra se sigue en la primera: vale la fila que está enfrente.
  const destino = (c, columna) => {
    if (!pareja || !columna || c.columna === columna) return c.r
    const j = pareja.pares[pareja.de[c.i]][columna === 'o' ? 0 : 1]
    return j >= 0 ? rows[j] : c.r
  }
  const arrastra = (e) => {
    const a = origen.current
    if (!a || !(e.buttons & 1)) return
    const caja = el.getBoundingClientRect()
    if (e.clientY < caja.top + RH) el.scrollTop -= RH * 2
    else if (e.clientY > caja.bottom - RH) el.scrollTop += RH * 2
    const c = celdaDe(document.elementFromPoint(e.clientX, e.clientY))
    if (!c || (!arrastre.current.movido && c.r === a.r)) return
    const rg = rango(analizado.raw, a.r, destino(c, a.columna), a.columna)
    if (!rg) return
    arrastre.current.movido = true
    arrastre.current.rg = rg
    setSel((p) => (p && p.lado === rg.lado && p.desde === rg.desde && p.hasta === rg.hasta ? p : rg))
    ocultaWhy()
  }
  suelta.current = () => {
    const a = arrastre.current
    arrastre.current = null
    if (el) delete el.dataset.arrastra
    if (a && a.movido) abreForm(a.rg)
  }
  const fin = useCallback(() => {
    window.removeEventListener('pointerup', fin)
    window.removeEventListener('pointercancel', fin)
    suelta.current?.()
  }, [])
  useEffect(() => () => {
    window.removeEventListener('pointerup', fin)
    window.removeEventListener('pointercancel', fin)
  }, [])
  // El ratón o el lápiz sobre la numeración. Con el dedo no se arrastra (se desplaza la página): el rango se elige en el
  // formulario, «Desde la línea».
  const pulsaNumero = (e) => {
    if (!comenta || e.button !== 0 || e.pointerType === 'touch') return
    const g = e.target.closest('.g')
    const c = g && celdaDe(g)
    if (!c) return
    if (e.shiftKey) {
      e.preventDefault()
      const enCursor = cur >= 0 && rows[cur] && rows[cur][0] <= K.del ? { r: rows[cur], columna: dos ? (rows[cur][0] === K.del ? 'o' : rows[cur][0] === K.add ? 'n' : lado) : undefined } : null
      const a = (origen.current = origen.current || enCursor || { r: c.r, columna: c.columna })
      abreForm(rango(analizado.raw, a.r, destino(c, a.columna), a.columna))
      return
    }
    if (!e.target.closest('.no, .cm-mas')) return
    e.preventDefault() // sin esto se seleccionaría el texto al arrastrar
    el.focus({ preventScroll: true })
    origen.current = { r: c.r, columna: c.columna }
    if (!dentro(sel, c.r)) setSel(null) // pulsar el botón dentro del rango elegido lo comenta entero
    arrastre.current = { movido: false, rg: null }
    el.dataset.arrastra = ''
    window.addEventListener('pointerup', fin)
    window.addEventListener('pointercancel', fin)
  }
  const columnaDe = (r) => (dos ? (r[0] === K.del ? 'o' : r[0] === K.add ? 'n' : lado) : undefined)
  const extiende = (paso) => {
    if (cur < 0 || cur >= rows.length) return muevePuntero(filaEn(offsets, el.scrollTop))
    const r = rows[cur]
    if (r[0] > K.del) return muevePuntero(visual(cur) + paso)
    let a = sel && origen.current
    if (!a) a = origen.current = { r, columna: columnaDe(r) }
    const sig = siguiente(analizado.raw, r, paso, a.columna)
    const rg = sig && rango(analizado.raw, a.r, sig, a.columna)
    if (!rg || (numeroLado(sig, rg.lado) && rg.ultima !== sig)) {
      window.jighub?.anuncia?.(rg ? tx('The range can’t have more lines', 'El rango no puede tener más líneas') : tx('The range can’t leave this block', 'El rango no puede salir de este bloque'))
      return
    }
    ocultaWhy()
    seguir.current = sig
    setSel(rg)
  }
  useLayoutEffect(() => {
    const r = seguir.current
    if (!r) return
    seguir.current = null
    const i = rows.indexOf(r)
    if (i < 0 || !sel) return
    setCur(i)
    muestraFila(el, offsets[visual(i)], RH)
    const cuantas = sel.desde === sel.hasta
      ? tx(`Line ${sel.desde} selected`, `Línea ${sel.desde} elegida`)
      : tx(`Lines ${sel.desde} to ${sel.hasta} selected`, `Líneas ${sel.desde} a ${sel.hasta} elegidas`)
    const antes = sel.lado === 'o' ? tx(', from before the change', ', de antes del cambio') : ''
    window.jighub?.anuncia?.(tx(`${cuantas}${antes}. c or Enter to comment, Esc to clear.`, `${cuantas}${antes}. c o Intro para comentar, Esc para soltar.`))
  }, [rows, sel])
  const limpia = () => {
    origen.current = null
    setSel(null)
  }
  const coincidencias = useMemo(() => {
    if (!ql) return []
    const r = []
    for (let i = 0; i < rows.length; i++) if (rows[i][0] <= K.del && rows[i][3].toLowerCase().includes(ql)) r.push(i)
    // en dos columnas se salta de arriba abajo y, en la misma fila, primero la izquierda
    if (pareja) r.sort((x, y) => pareja.de[x] - pareja.de[y] || x - y)
    return r
  }, [rows, ql, pareja])

  // Al cambiar de archivo: limpiar búsqueda y cursor, y recuperar el desplazamiento guardado.
  useLayoutEffect(() => {
    setQ(''); setMi(0); setCur(-1); setLado('n'); limpia(); ocultaWhy()
    if (el) { el.scrollTop = recuerdoSrc.scroll[fi] || 0; el.scrollLeft = 0 }
  }, [fi, el])
  // Un enlace a líneas: quedan elegidas (así no se pliegan) y el diff se desplaza hasta la primera. Si estaban plegadas, la
  // primera pasada las despliega y la siguiente las encuentra.
  useEffect(() => {
    if (enlace && !enlace.lado) {
      // El enlace era solo al archivo: ya está abierto, y se lleva a la vista (en el teléfono quedaba bajo la cabecera).
      document.querySelector('.diff-marco')?.scrollIntoView({ block: 'nearest' })
      return enlaceHecho()
    }
    if (!enlace || !el || !rows.length) return
    const clave = enlace.lado + enlace.desde
    if (!analizado.raw.some((r) => clavesDe(r).includes(clave))) {
      com.avisa(tx('The linked line isn’t in this diff: the file may have changed.', 'La línea del enlace no está en este diff: puede que el archivo haya cambiado.'))
      return enlaceHecho()
    }
    const rg = { lado: enlace.lado, desde: enlace.desde, hasta: enlace.hasta }
    setSel((p) => (p && p.lado === rg.lado && p.desde === rg.desde && p.hasta === rg.hasta ? p : rg))
    const i = rows.findIndex((r) => clavesDe(r).includes(clave))
    if (i < 0) return
    setCur(i)
    setLado(enlace.lado)
    muestraFila(el, offsets[visual(i)], RH, true)
    window.jighub?.anuncia?.(rg.desde === rg.hasta
      ? tx(`Link to line ${rg.desde}`, `Enlace a la línea ${rg.desde}`)
      : tx(`Link to lines ${rg.desde} to ${rg.hasta}`, `Enlace a las líneas ${rg.desde} a ${rg.hasta}`))
    enlaceHecho()
  }, [enlace, el, rows])
  // La línea (o las líneas) a las que apuntaría un enlace ahora: lo elegido o, si no, la del cursor.
  const rangoDeEnlace = () => {
    if (sel) return { lado: sel.lado, desde: sel.desde, hasta: sel.hasta }
    const r = cur >= 0 ? rows[cur] : null
    if (!r || !claveFila(r)) return null
    const col = dos && r[0] === K.ctx ? lado : claveFila(r)[0]
    const n = col === 'o' ? r[1] : r[2]
    return n ? { lado: col, desde: n, hasta: n } : null
  }
  // La página que arma el parche de este archivo, o del tramo de la línea elegida (code_parche.go).
  const hrefParche = (rg) => `${deshacer || traer}&archivo=${encodeURIComponent(file.path)}${rg ? `&linea=${rg.desde}${rg.lado === 'o' ? '&lado=antes' : ''}` : ''}`
  const ponEnlace = (rg) => {
    window.history.replaceState(window.history.state, '', hashDeEnlace(file.path, rg))
    recuerdoSrc.hecho = window.location.hash // ya estamos ahí: al repintarse la página no vuelve a saltar
  }
  const copiaEnlace = () => {
    const rg = rangoDeEnlace()
    if (!rg) return
    ponEnlace(rg)
    const mal = () => window.jighub?.toast?.(tx('Couldn’t copy: copy the address from the address bar.', 'No se pudo copiar: copia la dirección de la barra.'), 'peligro')
    if (!navigator.clipboard) return mal()
    navigator.clipboard.writeText(window.location.href).then(() => window.jighub?.toast?.(tx('Link to the lines copied', 'Enlace a las líneas copiado'), 'ok'), mal)
  }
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
    if (rows[i][0] !== K.ctx) setLado(rows[i][0] === K.del ? 'o' : 'n')
    muestraFila(el, offsets[visual(i)], RH, true)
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
    diana.current = { i: -1, lado: undefined, espera: false, teclado: false }
    setWhy(null)
  }
  // Una línea sin cambios está en las dos columnas: `columna` dice cuál de las dos.
  const filaDom = (i, columna) => el && el.querySelector(`.f[data-i="${i}"]${dos && columna ? `[data-lado="${columna}"]` : ''}`)
  // Se pregunta al detenerse en la fila. La que ya se preguntó no se repite (ni se vuelve a anunciar).
  const programaWhy = (i, teclado, columna) => {
    const linea = lineaDe(rows[i])
    const c = consulta(whyTpl, file, linea)
    if (!c) return ocultaWhy()
    if (diana.current.i === i && diana.current.lado === columna && !diana.current.espera) return
    ocultaWhy()
    diana.current = { i, lado: columna, espera: true, teclado }
    const n = numeroEn(rows[i], columna)
    tWhy.current = setTimeout(async () => {
      diana.current.espera = false
      const ac = (abortWhy.current = new AbortController())
      let d
      try { d = await motivoDe(c, ac.signal) } catch { return }
      const fila = filaDom(i, columna)
      if (!d || ac.signal.aborted || !fila) return
      const caja = el.parentElement.getBoundingClientRect(), r = fila.getBoundingClientRect()
      const abajo = r.bottom - caja.top + 6
      const izq = dos ? r.left - caja.left + 72 : 96
      setWhy({ d, tipo: linea.tipo, n, top: abajo + 90 > caja.height ? Math.max(4, r.top - caja.top - 74) : abajo, left: Math.min(izq, Math.max(8, caja.width - 480)) })
    }, 220)
  }
  // Puntero (no el dedo, que abre la hoja al tocar el número). Arrastrando se está seleccionando texto, y el botón de comentar
  // no se tapa.
  const sobre = (e) => {
    if (arrastre.current) return arrastra(e)
    if (e.pointerType === 'touch') return
    const fila = !e.buttons && !e.target.closest('.cm-mas') && e.target.closest('.f')
    if (fila) programaWhy(+fila.dataset.i, false, fila.dataset.lado)
    else ocultaWhy()
  }
  // Al seleccionar en una columna, la otra no entra en lo copiado (diff.css).
  const pulsa = (e) => {
    const celda = dos && e.target.closest('.par > [data-lado]')
    if (celda) e.currentTarget.dataset.sel = celda.dataset.lado
    pulsaNumero(e)
  }

  // En pantallas táctiles o estrechas, tocar el número abre la hoja de autoría (la de la vista de archivo) sin tapar la línea.
  const abreAutoria = async (no, conTeclado) => {
    const { i: indice, lado: columna } = no.closest('.f').dataset
    const i = +indice
    const linea = lineaDe(rows[i])
    const c = consulta(whyTpl, file, linea)
    if (!c) return
    ocultaWhy()
    setCur(i)
    if (columna) setLado(columna)
    const n = numeroEn(rows[i], columna), caja = el, ac = new AbortController()
    const hoja = abreHoja(n, (devuelveFoco) => {
      ac.abort()
      caja.style.paddingBottom = ''
      if (!devuelveFoco) return
      // Si la fila se volvió a pintar, el número que se ve (en el teléfono solo hay uno).
      const destino = no.isConnected ? no : [...(filaDom(i, columna)?.querySelectorAll('.no:not(:empty)') || [])].find((x) => x.offsetWidth)
      if (!destino) return caja.focus({ preventScroll: true })
      destino.tabIndex = -1
      destino.focus({ preventScroll: true })
    })
    const aparta = () => {
      const fila = filaDom(i, columna)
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
    const nota = notaHoja(hoja.panel, tx('Finding who wrote it…', 'Buscando quién la escribió…'))
    aparta()
    if (conTeclado) hoja.cerrar.focus({ preventScroll: true })
    let d
    try { d = await motivoDe(c, ac.signal) } catch { return }
    if (!hoja.panel.isConnected) return
    if (d) {
      nota.remove()
      pintaCambio(hoja.panel, d)
      // «¿Por qué?» sobre esa línea, en el archivo como queda o, en lo borrado, como estaba antes.
      const antes = rows[i]?.[0] === K.del || columna === 'o'
      const base = antes ? verAntes : ver
      if (base) {
        const acciones = hoja.panel.appendChild(document.createElement('div'))
        acciones.className = 'autoria-linea-acciones'
        const a = acciones.appendChild(document.createElement('a'))
        a.className = 'btn btn-secundario'
        a.setAttribute('hx-boost', 'false')
        a.href = `${enRuta(base, (antes && file.old_path) || file.path)}?porque=1#L${n}`
        a.textContent = tx('Why?', '¿Por qué?')
      }
    } else nota.textContent = tx('We couldn’t find who wrote this line.', 'No pudimos saber quién escribió esta línea.')
    aparta()
    window.jighub?.anuncia?.(d ? dice(d, linea.tipo, n) : nota.textContent)
  }
  const toca = (e) => {
    const no = e.target.closest('.no')
    if (!no || e.shiftKey) return
    if (whyTpl && getComputedStyle(el).getPropertyValue('--autoria-al-tocar').trim()) return abreAutoria(no, e.detail === 0)
    // Pulsar el número de una línea la elige y deja su enlace en la barra de direcciones.
    const c = celdaDe(no)
    if (!c || !no.textContent || dentro(sel, c.r)) return
    const col = dos ? c.columna : claveFila(c.r)[0]
    const n = col === 'o' ? c.r[1] : c.r[2]
    if (!n) return
    const rg = { lado: col, desde: n, hasta: n }
    origen.current = { r: c.r, columna: c.columna }
    setCur(c.i)
    setLado(col)
    setSel(rg)
    ponEnlace(rg)
  }
  // Las filas cambian de sitio (pliegues, comentarios): lo que se enseñaba ya no es de esa posición.
  useEffect(() => ocultaWhy(), [rows.length, dos])
  useEffect(() => () => { clearTimeout(tWhy.current); abortWhy.current?.abort(); cierraHoja() }, [])
  // Esc quita la etiqueta sin mover el puntero ni el cursor (WCAG 1.4.13).
  useEffect(() => {
    if (!why) return
    const f = (e) => { if (e.key === 'Escape') setWhy(null) }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [why])

  const ponCursor = (i, columna) => {
    setCur(i)
    muestraFila(el, offsets[visual(i)], RH)
    // El cursor es solo visual: el lector necesita oír la línea.
    window.jighub?.anuncia?.(diceFila(rows[i], columna) + (movida.has(rows[i]) ? tx('. Moved line', '. Línea movida') : ''))
    programaWhy(i, true, columna)
  }
  // v es una fila visual. La columna se recuerda al pasar por un hueco.
  const muevePuntero = (v) => {
    if (!total) return
    const i = logica(Math.max(0, Math.min(total - 1, v)), lado)
    ponCursor(i, dos ? (rows[i][0] === K.del ? 'o' : rows[i][0] === K.add ? 'n' : lado) : undefined)
  }
  const cambiaColumna = (columna) => {
    setLado(columna)
    if (cur < 0 || cur >= rows.length) return muevePuntero(filaEn(offsets, el.scrollTop))
    const par = pareja.pares[pareja.de[cur]]
    if (par[columna === 'o' ? 0 : 1] >= 0) ponCursor(enColumna(par, columna), columna)
  }
  const tecla = (e) => {
    // Lo que se escribe o se pulsa en los comentarios (dentro de esta región) es suyo.
    if (e.ctrlKey || e.metaKey || e.altKey || e.target.closest('.cm-col')) return
    const pag = Math.max(1, Math.floor(el.clientHeight / RH) - 1)
    if (dos && (e.key === 'ArrowLeft' || e.key === 'ArrowRight')) {
      e.preventDefault()
      const izq = e.key === 'ArrowLeft'
      if (e.shiftKey) el.scrollLeft += izq ? -PASO_X : PASO_X
      else cambiaColumna(izq ? 'o' : 'n')
      return
    }
    const sinCursor = cur < 0 || cur >= rows.length
    const ini = sinCursor ? filaEn(offsets, el.scrollTop) : visual(cur)
    const vertical = e.key === 'ArrowDown' || e.key === 'ArrowUp'
    if (vertical && e.shiftKey && comenta) return (e.preventDefault(), extiende(e.key === 'ArrowDown' ? 1 : -1))
    if (e.key === 'Escape' && sel) {
      e.preventDefault()
      e.stopPropagation()
      limpia()
      window.jighub?.anuncia?.(tx('Range cleared', 'Rango suelto'))
      return
    }
    if (vertical || ['PageUp', 'PageDown', 'Home', 'End'].includes(e.key)) limpia()
    if (e.key === 'ArrowDown') (e.preventDefault(), muevePuntero(sinCursor ? ini : ini + 1))
    else if (e.key === 'ArrowUp') (e.preventDefault(), muevePuntero(ini - 1))
    else if (e.key === 'PageDown') (e.preventDefault(), muevePuntero(ini + pag))
    else if (e.key === 'PageUp') (e.preventDefault(), muevePuntero(ini - pag))
    else if (e.key === 'y' && atajosOn() && rangoDeEnlace()) (e.preventDefault(), copiaEnlace())
    else if (((e.key === 'c' && atajosOn()) || (e.key === 'Enter' && e.target === el)) && comenta && (sel || (!sinCursor && claveFila(rows[cur])))) (e.preventDefault(), sel ? abreForm(sel) : comenta(cur))
    else if (e.key === 'Home') (e.preventDefault(), muevePuntero(0))
    else if (e.key === 'End') (e.preventDefault(), muevePuntero(total - 1))
  }
  // n y p (y sus botones): la tanda de cambios siguiente o anterior; acabadas las del archivo, las del que sigue en la lista.
  const conSaltos = conLineas && !plegado && !sinLineas
  const vaA = (i) => {
    setLado(rows[i][0] === K.del ? 'o' : 'n')
    ponCursor(i, dos ? (rows[i][0] === K.del ? 'o' : 'n') : undefined)
  }
  const saltaCambio = (d) => {
    const sinCursor = cur < 0 || cur >= rows.length
    // Sin cursor se cuenta desde lo que se ve: el cambio de la primera fila a la vista también vale.
    const desde = !conSaltos ? -1 : sinCursor ? logica(Math.min(total - 1, filaEn(offsets, el?.scrollTop || 0)), lado) - (d > 0 ? 1 : 0) : cur
    const i = conSaltos && total ? salto(rows, desde, d) : -1
    if (i >= 0) return (limpia(), vaA(i))
    if (!otroArchivo(d)) window.jighub?.anuncia?.(d > 0 ? tx('No more changes', 'No hay más cambios') : tx('No earlier changes', 'No hay cambios antes'))
  }
  const alSaltar = useRef(null)
  alSaltar.current = saltaCambio
  useEffect(() => {
    const f = (e) => {
      if ((e.key !== 'n' && e.key !== 'p') || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey || !atajosOn()) return
      if (e.target.closest && e.target.closest('input,textarea,select,[contenteditable],dialog')) return
      e.preventDefault()
      alSaltar.current(e.key === 'n' ? 1 : -1)
    }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [])
  // Al llegar desde otro archivo: a su primer cambio (o al último, si se venía hacia atrás), cuando ya hay filas.
  useEffect(() => {
    const d = irA.current
    if (!d) return
    if (!file.pending && !conSaltos) irA.current = 0
    if (!conSaltos || !el || !rows.length) return
    irA.current = 0
    const i = salto(rows, d > 0 ? -1 : rows.length, d)
    if (i >= 0) vaA(i)
  }, [el, rows])

  // Del resumen a una línea: si cae en un tramo plegado se despliega y el cursor va cuando las filas estén puestas.
  const esperada = useRef(null)
  const irALinea = (ladoDef, n) => {
    const k = conSaltos ? filaDeLinea(analizado.raw, ladoDef, n) : -1
    if (k < 0) return window.jighub?.anuncia?.(tx('That line isn’t in this diff', 'Esa línea no está en este diff'))
    const r = analizado.raw[k]
    const i = rows.indexOf(r)
    if (i >= 0) return (limpia(), vaA(i))
    const pliegue = rows.findLast((x) => x[0] === K.pliegue && x[1] <= k)
    if (!pliegue) return
    esperada.current = r
    abre(fi, pliegue[1])
  }
  // Un salto pedido desde fuera (el comentario sin resolver que sigue), cuando las filas de su archivo estén puestas.
  useEffect(() => {
    const d = aHilo.current
    if (!d || d.path !== file.path) return
    if (!d.n) { // sobre el archivo entero: está encima del diff, haya líneas o no
      const c = cajaArchivo.current?.querySelector('.hilo:not(.hilo-resuelto) .com')
      if (!c) return
      aHilo.current = null
      c.scrollIntoView({ block: 'nearest' })
      return c.focus({ preventScroll: true })
    }
    if (file.pending || (conSaltos && (!el || !rows.length))) return
    aHilo.current = null
    irALinea(d.lado, d.n)
  }, [el, rows, hilos?.pedido])
  useEffect(() => {
    const i = esperada.current ? rows.indexOf(esperada.current) : -1
    if (i < 0) return
    esperada.current = null
    vaA(i)
  }, [rows])

  const teclaBusca = (e) => {
    if (e.isComposing || e.keyCode === 229) return // Intro y Escape son del teclado que compone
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
    ? { t: tx('Binary file', 'Archivo binario'), x: tx('jighub doesn’t show its contents. It changed, but there are no lines to compare.', 'jighub no muestra su contenido. Cambió, pero no hay líneas que comparar.') }
    : file.gone
      ? { t: tx('The diff can’t be shown', 'El diff no se puede mostrar'), x: file.note }
    : !file.diff && file.truncated
      ? { t: tx('Not compared line by line', 'Sin comparar línea a línea'), x: file.note || tx('The diff is too large to show.', 'El diff es demasiado grande para mostrarlo.') }
    : file.empty_dir
      ? { t: tx('Empty folder', 'Carpeta vacía'), x: '' }
    : !file.diff
      ? {
          t: file.op === 'rename' ? tx('Only the name changed', 'Solo cambió el nombre') : file.op === 'add' ? tx('Empty file', 'Archivo vacío') : tx('No content changes', 'Sin cambios de contenido'),
          x: file.op === 'rename' ? tx('The file’s contents are the same as before.', 'El contenido del archivo es el mismo que antes.') : file.note || '',
        }
      : null

  const marcasDe = (claves) => (claves.some((k) => marcadas.has(k)) ? ' marca' : '') + (claves.some((k) => elegidas.has(k)) ? ' elegida' : '')
  const columna = (i, lr) => {
    const r = i >= 0 ? rows[i] : null
    const esCur = !!r && i === cur && (r[0] !== K.ctx || lr === lado)
    const no = r ? numeroLado(r, lr) : 0
    return (
      <Celda r={r} i={i} lado={lr} q={ql} cur={esCur} activa={esCur && !!ql} iconos={iconos} color={color} sim={sim} huecos={huecos} palabras={palabras}
        marcas={(no ? marcasDe([lr + no]) : '') + (movida.has(r) ? ' mv' : '')} an={an} comenta={comenta && r && claveFila(r) ? comenta : null} />
    )
  }
  const colgante = (w) => (
    <Colgante key={w.clave} w={w} com={com} base={base} tx={numero} path={file.path} ancho={dos ? 0 : ancho} onAlto={altoReal}
      ponDesde={(desde) => setNuevo((p) => (p ? { ...p, desde } : p))} cierraNuevo={() => { setNuevo(null); el?.focus({ preventScroll: true }) }} />
  )
  // La fila visual v. Un tramo, un pliegue o el aviso tras una línea sin cambios ocupan las dos columnas.
  const filaVisual = (v) => {
    const [izq, der] = pareja ? pareja.pares[v] : [v, v]
    const r = izq >= 0 ? rows[izq] : null
    if (!pareja || (izq === der && r[0] !== K.ctx)) {
      const w = colgantes.get(izq)
      return (
        <Fragment key={v}>
          <Fila r={r} i={izq} q={ql} cur={izq === cur} iconos={iconos} activa={izq === cur && !!ql} color={color} sim={sim} huecos={huecos} palabras={palabras}
            marcas={marcasDe(clavesDe(r)) + (movida.has(r) ? ' mv' : '')} an={an} comenta={comenta && claveFila(r) ? comenta : null}
            abre={(inicio) => { abre(fi, inicio); if (el) el.focus() }} />
          {w?.a && <Anotacion key={w.a.clave} w={w.a} ancho={dos ? 0 : ancho} onAlto={altoReal} />}
          {w?.o && colgante(w.o)}
          {w?.n && colgante(w.n)}
        </Fragment>
      )
    }
    // Los hilos cuelgan bajo su columna: a la izquierda los de lo quitado; a la derecha los demás.
    const wIzq = izq >= 0 ? colgantes.get(izq)?.o : undefined
    const wDer = der >= 0 ? colgantes.get(der)?.n : undefined
    const wAn = der >= 0 ? colgantes.get(der)?.a : undefined
    return (
      <Fragment key={v}>
        <div class="par" style={{ width: ancho ? ancho + 'px' : undefined }}>
          {columna(izq, 'o')}
          {columna(der, 'n')}
        </div>
        {wAn && (
          <div class="an-par" style={{ width: ancho ? ancho + 'px' : undefined }}>
            <Anotacion key={wAn.clave} w={wAn} ancho={0} onAlto={altoReal} />
          </div>
        )}
        {(wIzq || wDer) && (
          <div class="cm-par" style={{ width: ancho ? ancho + 'px' : undefined }}>
            {wIzq ? colgante(wIzq) : <div class="cm-vacio" />}
            {wDer ? colgante(wDer) : <div class="cm-vacio" />}
          </div>
        )}
      </Fragment>
    )
  }

  // Lo que oye quien usa lector de pantalla al entrar en las líneas.
  const etiquetaLineas = () => {
    const columnas = dos ? tx(', split: before and after', ', en dos columnas: antes y después') : ''
    const quien = whyTpl ? tx(' and say who wrote each one', ' y dicen quién escribió cada una') : ''
    const cambia = dos ? tx(', left and right switch columns', ', izquierda y derecha cambian de columna') : ''
    const varias = comenta ? tx(', Shift with those arrows selects several and Enter comments on the selection', ', Mayús con esas flechas elige varias e Intro comenta lo elegido') : ''
    return tx(`Lines of ${file.path}${columnas}. Up and down arrows move through the lines${quien}${cambia}${varias}.`, `Líneas de ${file.path}${columnas}. Flechas arriba y abajo recorren las líneas${quien}${cambia}${varias}.`)
  }

  return (
    <section class="dv" aria-label={tx(`Diff of ${file.path}`, `Diff de ${file.path}`)}>
      <div class="dv-barra">
        <button type="button" class="btn btn-pequeno dv-archivos" onClick={muestraLista}>
          <I n="list" iconos={iconos} />{tx('Files', 'Archivos')}
        </button>
        <div class="dv-ruta" title={file.old_path ? `${file.old_path} → ${file.path}` : file.path}>
          {file.old_path ? <span>{file.old_path} →</span> : dir && <span>{dir}</span>}
          <b>{nom}</b>
        </div>
        <div class="dv-acciones">
          <button type="button" class="boton-icono" aria-label={tx('Copy path', 'Copiar la ruta')} title={tx('Copy path', 'Copiar la ruta')} data-copiar={file.path} data-copiado={tx('Path copied', 'Ruta copiada')}>
            <I n="copy" iconos={iconos} />
          </button>
          <Delta a={file.added || 0} r={file.removed || 0} />
          {com.puede && (
            <button type="button" ref={botonArchivo} class="boton-icono" aria-label={tx('Comment on the whole file', 'Comentar el archivo entero')} title={tx('Comment on the whole file, not a line', 'Comentar el archivo entero, sin línea')} aria-expanded={!!escribeArchivo}
              onClick={() => (escribeArchivo ? cajaArchivo.current?.querySelector('textarea')?.focus() : setEscribeArchivo('abre'))}>
              <I n="message-square-plus" iconos={iconos} />
            </button>
          )}
          {ver && file.op !== 'delete' && (
            <a class="btn btn-pequeno btn-fantasma" href={enRuta(ver, file.path)} title={tx('The file as it ends up', 'El archivo como queda')}>
              <I n="file" iconos={iconos} />{tx('View file', 'Ver archivo')}
            </a>
          )}
          {verAntes && file.op === 'delete' && (
            <a class="btn btn-pequeno btn-fantasma" href={enRuta(verAntes, file.path)} title={tx('The file as it was before deletion', 'El archivo como era antes de borrarlo')}>
              <I n="file" iconos={iconos} />{tx('View before deletion', 'Ver antes de borrarlo')}
            </a>
          )}
          {/* Un binario no tiene líneas que comparar: el de antes se abre aparte. */}
          {verAntes && file.binary && !file.image && file.op !== 'add' && file.op !== 'delete' && (
            <a class="btn btn-pequeno btn-fantasma" href={enRuta(verAntes, file.old_path || file.path)} title={tx('The file as it was before this change', 'El archivo como era antes de este cambio')}>
              <I n="file" iconos={iconos} />{tx('View before', 'Ver antes')}
            </a>
          )}
          {!sinTexto && !plegado && !sinLineas && rangoDeEnlace() && (
            <button type="button" class="btn btn-pequeno btn-fantasma" title={tx('Copy the link to the selected lines (y)', 'Copiar el enlace a las líneas elegidas (y)')} onClick={copiaEnlace}>
              <I n="link" iconos={iconos} />{tx('Copy link', 'Copiar enlace')}
            </button>
          )}
          {(deshacer || traer) && conLineas && (
            <a class="btn btn-pequeno btn-fantasma" href={hrefParche()} title={deshacer
              ? tx('See the change that puts this file back the way it was', 'Ver el cambio que devuelve este archivo a como estaba')
              : tx('See what would change in principal if this file were brought over', 'Ver qué cambiaría en principal al traer este archivo')}>
              <I n="corner-down-right" iconos={iconos} />{deshacer ? tx('Undo file', 'Deshacer archivo') : tx('Bring file to principal', 'Traer archivo a principal')}
            </a>
          )}
          {(deshacer || traer) && conLineas && !plegado && !sinLineas && (file.op === 'modify' || file.op === 'rename') && rangoDeEnlace() && (
            <a class="btn btn-pequeno btn-fantasma" href={hrefParche(rangoDeEnlace())} title={tx('Only the hunk of the selected line', 'Solo el tramo de la línea elegida')}>
              {deshacer ? tx('Undo hunk', 'Deshacer tramo') : tx('Bring hunk', 'Traer tramo')}
            </a>
          )}
          {conCodigo && !plegado && (
            <div class="conmutador" role="group" aria-label={tx('How to view the SVG', 'Cómo ver el SVG')}>
              <button type="button" aria-pressed={!verCodigo} onClick={() => setEligeCodigo(false)}>{tx('Image', 'Imagen')}</button>
              <button type="button" aria-pressed={verCodigo} onClick={() => setEligeCodigo(true)}>{tx('Code', 'Código')}</button>
            </div>
          )}
          {conCeldas && conTexto && !plegado && (
            <div class="conmutador" role="group" aria-label={tx('How to compare this file', 'Cómo comparar este archivo')}>
              <button type="button" aria-pressed={comoCeldas} onClick={() => setEligeLineas(false)}>{documento ? tx('Preview', 'Vista') : tx('Cells', 'Celdas')}</button>
              <button type="button" aria-pressed={!comoCeldas} onClick={() => setEligeLineas(true)}>{tx('Lines', 'Líneas')}</button>
            </div>
          )}
          {conSaltos && (
            <span role="group" aria-label={tx('Jump between changes', 'Saltar entre cambios')}>
              <button type="button" class="boton-icono" title={tx('Previous change (p)', 'Cambio anterior (p)')} aria-label={tx('Previous change', 'Cambio anterior')} onClick={() => saltaCambio(-1)}><I n="chevron-up" iconos={iconos} /></button>
              <button type="button" class="boton-icono" title={tx('Next change (n)', 'Cambio siguiente (n)')} aria-label={tx('Next change', 'Cambio siguiente')} onClick={() => saltaCambio(1)}><I n="chevron-down" iconos={iconos} /></button>
            </span>
          )}
          {hilos && hilos.n > 0 && (
            <button type="button" class="btn btn-fantasma btn-pequeno" title={tx('Go to the next unresolved comment (h; H for the previous one)', 'Ir al comentario sin resolver que sigue (h; H, al anterior)')} onClick={() => hilos.salta(1)}>{tx(`${hilos.n} unresolved`, `${hilos.n} sin resolver`)}</button>
          )}
          {ofreceDos && (
            <div class="conmutador dv-modo" role="group" aria-label={tx('Diff layout', 'Diseño del diff')}>
              <button type="button" aria-pressed={!dos} title={tx('Unified (d)', 'Unificado (d)')} onClick={() => cambiaModo('uni')}>{tx('Unified', 'Unificado')}</button>
              <button type="button" aria-pressed={dos} title={tx('Split: before and after (d)', 'Dos columnas: antes y después (d)')} onClick={() => cambiaModo('dos')}>{tx('Split', 'Dos columnas')}</button>
            </div>
          )}
          {conLineas && !plegado && !sinLineas && admiteDos(file) && (
            <label class="dv-esp" title={tx('Whitespace-only or indentation-only changes show as unchanged', 'Lo que solo cambió en espacios o sangría se ve como sin cambios')}>
              <input type="checkbox" checked={ocultar} onChange={(e) => { setCur(-1); limpia(); ocultaWhy(); ponOcultar(e.currentTarget.checked) }} />
              <span>{tx('Hide whitespace', 'Ocultar espacios')}</span>
            </label>
          )}
          {todo && conLineas && !plegado && !sinLineas && (
            <label class="dv-esp" title={tx('Loads the rest of the file: each unchanged stretch unfolds in place', 'Trae el resto del archivo: cada tramo sin cambios se despliega donde está')}>
              {/* sin «disabled»: la casilla perdería el foco del teclado mientras llega el archivo */}
              <input type="checkbox" checked={todo.puesto} aria-busy={todo.pidiendo} onChange={(e) => { if (todo.pidiendo) { e.currentTarget.checked = false; return } setCur(-1); limpia(); ocultaWhy(); todo.pon(e.currentTarget.checked) }} />
              <span aria-live="polite">{todo.fallo || tx('Whole file', 'Archivo entero')}</span>
            </label>
          )}
          {resumen && (
            <label class="dv-esp" title={tx('Functions and types touched in the file, and risk signals', 'Funciones y tipos tocados en el archivo, y señales de riesgo')}>
              <input type="checkbox" checked={resumen.puesto} onChange={(e) => resumen.pon(e.currentTarget.checked)} />
              <span>{tx('Summary', 'Resumen')}</span>
            </label>
          )}
          {vv.puede && (
            <label class="dv-visto" title={tx('Mark as viewed (v)', 'Marcar como visto (v)')}>
              <input type="checkbox" checked={visto} onChange={(e) => vv.marca(file, e.currentTarget.checked)} />
              <span>{tx('Viewed', 'Visto')}</span>
            </label>
          )}
        </div>
        {!sinTexto && !plegado && !sinLineas && (
          <div class="dv-busca" role="search">
            <I n="search" iconos={iconos} />
            <label class="sr" for={`dv-b-${uid}`}>{tx('Search in this file', 'Buscar en este archivo')}</label>
            <input id={`dv-b-${uid}`} ref={busca} type="search" placeholder={tx('Search', 'Buscar')} value={q} autocomplete="off" spellcheck={false}
              onInput={(e) => { setQ(e.currentTarget.value); setMi(0) }} onKeyDown={teclaBusca} />
            {ql && (
              <span class="dv-cuenta" role="status">
                {coincidencias.length
                  ? tx(`${Math.min(mi, coincidencias.length - 1) + 1} of ${coincidencias.length}`, `${Math.min(mi, coincidencias.length - 1) + 1} de ${coincidencias.length}`)
                  : tx('Not in the diff', 'No está en el diff')}
                <button type="button" class="boton-icono" aria-label={tx('Previous result', 'Resultado anterior')} onClick={() => salta(-1)}><I n="chevron-up" iconos={iconos} /></button>
                <button type="button" class="boton-icono" aria-label={tx('Next result', 'Resultado siguiente')} onClick={() => salta(1)}><I n="chevron-down" iconos={iconos} /></button>
              </span>
            )}
          </div>
        )}
      </div>
      {resumen?.puesto && <Resumen datos={resumen.datos} fallo={resumen.fallo} archivo={file.path} tx={numero} irALinea={irALinea} filtra={resumen.filtra} />}
      {file.truncated && file.diff && !sinLineas && (
        <p class="dv-aviso" role="status">
          <I n="triangle-alert" iconos={iconos} />
          <span>{tx('The server cut this diff because it’s very large. You’re seeing only the part that arrived; the rest isn’t shown.', 'El servidor recortó este diff porque es muy grande. Ves solo la parte que llegó; el resto no se muestra.')}</span>
        </p>
      )}
      {dichoAn && !plegado && (
        <p class="dv-aviso" role="status">
          <I n="shield-check" iconos={iconos} />
          <span>{dichoAn}</span>
        </p>
      )}
      {ocultar && analizado?.ocultas > 0 && !plegado && !sinLineas && (
        <p class="dv-aviso" role="status">
          <I n="info" iconos={iconos} />
          <span>{txn(analizado.ocultas, ['%s line that only changed in whitespace shows as unchanged.', '%s lines that only changed in whitespace show as unchanged.'], ['%s línea que solo cambió en espacios sale como sin cambios.', '%s líneas que solo cambiaron en espacios salen como sin cambios.'])}</span>
        </p>
      )}
      {raros && !vistoPlegado && (
        <p class="dv-aviso" role="status">
          <I n="triangle-alert" iconos={iconos} />
          <span>{tx('This diff has characters that don’t show or that change the reading order. They’re marked with their code: check them before approving.', 'Este diff tiene caracteres que no se ven o que cambian el orden en que se lee. Van marcados con su código: míralos antes de aprobar.')}</span>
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
          <span>{txn(sinResolver, ['Marked as viewed, but it has %s unresolved comment: the diff stays open.', 'Marked as viewed, but it has %s unresolved comments: the diff stays open.'], ['Marcado como visto, pero tiene %s comentario sin resolver: el diff sigue abierto.', 'Marcado como visto, pero tiene %s comentarios sin resolver: el diff sigue abierto.'])}</span>
        </p>
      )}
      {(delArchivo.length > 0 || (escribeArchivo && com.puede)) && (
        <div class="dv-archivo" ref={cajaArchivo}>
          <DelArchivo hilos={delArchivo} nuevo={com.puede ? escribeArchivo : null} com={com} base={base} tx={numero} path={file.path}
            cierraNuevo={() => { setEscribeArchivo(null); botonArchivo.current?.focus({ preventScroll: true }) }} />
        </div>
      )}
      {!plegado && <Viejos hilos={com.hilos.filter((h) => h.outdated && h.path === file.path)} com={com} base={base} tx={numero} />}
      {!plegado && !comoCeldas && <Viejos deCeldas hilos={com.hilos.filter((h) => h.cell && !h.outdated && h.path === file.path)} com={com} base={base} tx={numero} />}
      {recogido && !vistoPlegado ? (
        <Estado icono="info" titulo={tx('Written by a tool', 'Lo escribe una herramienta')} texto={txn(file.added + file.removed, ['%s line changes and its diff is folded.', '%s lines change and its diff is folded.'], ['Cambian %s líneas y su diff está plegado.', 'Cambian %s líneas y su diff está plegado.'])} iconos={iconos}
          accion={<button type="button" class="btn" onClick={() => setAbiertoGen(file.path)}>{tx('Show diff', 'Mostrar el diff')}</button>} />
      ) : vistoPlegado ? (
        <Estado icono="circle-check" titulo={tx('File viewed', 'Archivo visto')} texto={tx('We folded its diff. It’s still marked as viewed.', 'Plegamos su diff. Sigue marcado como visto.')} iconos={iconos}
          accion={<button type="button" class="btn" onClick={() => vv.despliega(file.path)}>{tx('Show diff', 'Mostrar el diff')}</button>} />
      ) : comoImagen ? (
        <Imagenes url={`${recuerdoSrc.src}${recuerdoSrc.src.includes('?') ? '&' : '?'}imagen=1&archivo=${encodeURIComponent(file.path)}${file.old_path ? `&antes=${encodeURIComponent(file.old_path)}` : ''}`}
          nombre={file.path} pide={pide} textoError={textoError} Estado={Estado} iconos={iconos} />
      ) : comoCeldas ? (
        <Celdas url={`${recuerdoSrc.src}${recuerdoSrc.src.includes('?') ? '&' : '?'}celdas=1&archivo=${encodeURIComponent(file.path)}${file.old_path ? `&antes=${encodeURIComponent(file.old_path)}` : ''}`}
          nombre={file.path} pide={pide} textoError={textoError} verLineas={conTexto ? () => setEligeLineas(true) : null} Estado={Estado} iconos={iconos}
          com={com} base={base} tx={numero} />
      ) : file.pending ? (
        file.falla != null ? (
          <Estado error icono="triangle-alert" titulo={tx('Couldn’t load this file', 'No se pudo cargar este archivo')} texto={textoError(file.falla)} iconos={iconos}
            accion={<button type="button" class="btn" onClick={reintenta}><I n="refresh-cw" iconos={iconos} />{tx('Retry', 'Reintentar')}</button>} />
        ) : (
          <div class="diff-cargando" role="status" aria-busy="true">
            <span class="sr">{tx('Loading the file', 'Cargando el archivo')}</span>
            {Array.from({ length: 14 }, (_, i) => <i key={i} />)}
          </div>
        )
      ) : sinTexto ? (
        <Estado icono={file.binary ? 'file' : 'info'} titulo={sinTexto.t} texto={sinTexto.x} iconos={iconos} />
      ) : (
        <div class="dv-scroll" ref={setEl} tabindex={0} role="region" aria-label={etiquetaLineas()}
          data-why={whyTpl ? '' : undefined} data-rango={comenta ? '' : undefined} onKeyDown={tecla} onPointerDown={pulsa} onPointerMove={sobre} onMouseLeave={ocultaWhy} onClick={toca}
          onBlur={(e) => e.target === el && ocultaWhy()}>
          <div class={'dv-lienzo' + (dos ? ' dos' : '')} style={{ [dos ? '--tx' : '--w']: dos ? `${analizado.ancho}ch` : `calc(${analizado.ancho}ch + 120px)`, height: offsets[total] + 'px' }}>
            <div class="dv-ventana" style={{ transform: `translateY(${offsets[desde]}px)` }}>
              {Array.from({ length: Math.max(0, Math.min(b, total) - desde) }, (_, k) => filaVisual(desde + k))}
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
          {why.d.saltado && <p class="mut">{tx(`Skipped @${why.d.saltado} (format only)`, `Se saltó @${why.d.saltado} (solo formato)`)}</p>}
        </div>
      )}
    </section>
  )
}
const motivoDe = recuerdaMotivos(pide)

// ---------- isla ----------
function Isla({ el }) {
  const src = el.dataset.src
  const numero = el.dataset.tx
  const whyTpl = el.dataset.why || ''
  const iconos = el.dataset.iconos || ''
  const base = el.dataset.comentarios || ''
  const [cs, pon, recarga] = useComentarios(base, numero)
  const [aviso, setAviso] = useState('')
  const [faltanVisto, setFaltanVisto] = useState(false) // cerró la nota de «faltan hilos antiguos»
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
  const [modo, setModo] = useState(() => leeModo())
  const ponModo = (v) => {
    guardaModo(v)
    setModo(v)
  }
  const [ocultar, setOcultar] = useState(() => leeOcultar())
  const ponOcultar = (v) => {
    guardaOcultar(v)
    setOcultar(v)
    setAbiertos({}) // los pliegues se recuerdan por posición, y las filas cambian
  }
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
  const mios = useMios(el.dataset.mios || '')
  const [soloMios, setSoloMios] = useState(false)
  const nMios = useMemo(() => (mios ? files.reduce((n, f) => n + (mios.has(f.path) ? 1 : 0), 0) : 0), [files, mios])
  const filtraMios = soloMios && nMios > 0
  // ----- archivos vistos -----
  // En un @N, data-vistos es «1» y las rutas salen de la base; una propuesta trae las suyas.
  const deCambio = el.dataset.vistos === '1'
  const urlVistos = deCambio ? (base && numero ? `${base}/cambio/${numero}/vistos.json` : '') : el.dataset.vistos || ''
  const urlMarcar = deCambio ? `${base}/cambio/${numero}/visto` : el.dataset.marcar
  const [vs, setVs] = useVistos(urlVistos)
  const urlRes = urlResumen(src)
  const [conResumen, setConResumen] = useState(() => leeResumen())
  const ponResumen = (v) => {
    guardaResumen(v)
    setConResumen(v)
  }
  const [urgentes, setUrgentes] = useState(false) // «Primero lo delicado»: ordena la lista con el resumen
  const [carpetas, setCarpetas] = useState(() => leeCarpetas())
  const ponCarpetas = (v) => {
    guardaCarpetas(v)
    setCarpetas(v)
  }
  // Las carpetas plegadas se recuerdan por proyecto. Filtrando salen todas abiertas y lo que se pliegue entonces no se guarda.
  const proyecto = location.pathname.split('/').slice(0, 3).join('/')
  const [guardadas, setGuardadas] = useState(() => leePlegadas(proyecto))
  const [alFiltrar, setAlFiltrar] = useState(() => new Set())
  const filtrando = !!filtro.trim() || filtraMios
  useEffect(() => setAlFiltrar(new Set()), [filtro, filtraMios])
  const plegadas = filtrando ? alFiltrar : guardadas
  const ponPlegadas = (s) => {
    if (filtrando) return setAlFiltrar(s)
    guardaPlegadas(proyecto, s)
    setGuardadas(s)
  }
  const alternaCarpeta = (dir) => {
    const s = new Set(plegadas)
    if (!s.delete(dir)) s.add(dir)
    ponPlegadas(s)
  }
  // Ir a un archivo de una carpeta plegada (j, k, h, un enlace) la abre; al cargar, lo plegado se respeta.
  const rutaAntes = useRef('')
  const rutaElegida = files[sel]?.path || ''
  useEffect(() => {
    const antes = rutaAntes.current
    rutaAntes.current = rutaElegida
    if (!antes || !rutaElegida || antes === rutaElegida || !carpetas) return
    const s = revela(plegadas, rutaElegida)
    if (s !== plegadas) ponPlegadas(s)
  }, [rutaElegida])
  const res = useResumen(urlRes, !!urlRes && (conResumen || urgentes || pideResumen(filtro)))
  const vis = useMemo(() => {
    const entra = filtrar(filtro)
    const r = []
    for (let i = 0; i < files.length; i++) {
      if (filtraMios && !mios.has(files[i].path)) continue
      const f = files[i]
      if (entra(f, !!f.hash && vs.vistos[f.path] === f.hash, res.datos?.porRuta.get(f.path))) r.push(i)
    }
    const ordenados = urgentes && res.datos ? porUrgencia(r, files, res.datos) : r
    return carpetas ? porCarpetas(ordenados, files) : ordenados
  }, [files, filtro, filtraMios, mios, vs.vistos, res.datos, urgentes, carpetas])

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
  // n/p al acabar un archivo: 1 o -1 mientras el que sigue no haya llevado el cursor a su cambio.
  const irA = useRef(0)
  // Enlace a líneas (#archivo=…&linea=…): manda sobre el archivo que se recordaba. Pegar otro en la misma pestaña también vale.
  const [enlace, setEnlace] = useState(() => (m.hecho === window.location.hash ? null : leeEnlace(window.location.hash)))
  useEffect(() => {
    const f = () => { const e = leeEnlace(window.location.hash); if (e) setEnlace(e) }
    // Navegando sin recargar, la dirección puede cambiar después de que la isla se monte.
    const llega = () => { if (m.hecho !== window.location.hash) f() }
    window.addEventListener('hashchange', f)
    document.addEventListener('htmx:afterSettle', llega)
    return () => {
      window.removeEventListener('hashchange', f)
      document.removeEventListener('htmx:afterSettle', llega)
    }
  }, [])
  useEffect(() => {
    if (!enlace || estado.fase !== 'listo') return
    const i = files.findIndex((f) => f.path === enlace.path)
    if (i < 0) {
      setAviso(tx('The linked file isn’t in this diff.', 'El archivo del enlace no está en este diff.'))
      return setEnlace(null)
    }
    setFiltro('')
    setSoloMios(false)
    elige(i)
  }, [enlace, estado.fase])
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

  // data-entero es la dirección del archivo como queda, con {path}: solo donde el servidor la tiene.
  const [enteros, setEnteros] = useState({}) // ruta → 'pidiendo' | {lineas} | {fallo}
  const urlEntero = el.dataset.entero || ''
  const rutaSel = files[sel]?.path
  const tengo = enteros[rutaSel]
  const ponEntero = (si) => {
    const path = rutaSel, pos = sel
    const pon = (v) => {
      setEnteros((p) => ({ ...p, [path]: v }))
      setAbiertos((p) => ({ ...p, [pos]: [] })) // los pliegues van por posición, y las filas cambian
    }
    if (!si) return pon(undefined)
    pon('pidiendo')
    const url = urlEntero.replace('{path}', path.split('/').map(encodeURIComponent).join('/'))
    traeLineas(url)
      .then((lineas) => pon(lineas ? { lineas } : { fallo: tx('Too large to view in full', 'Demasiado grande para verlo entero') }))
      .catch(() => pon({ fallo: tx('Couldn’t load the file: retry', 'No se pudo traer el archivo: reintenta') }))
  }
  const todo = urlEntero && files[sel] && files[sel].op !== 'add' && files[sel].op !== 'delete'
    ? { puesto: !!tengo?.lineas, pidiendo: tengo === 'pidiendo', fallo: tengo?.fallo, pon: ponEntero }
    : null

  // Las filas que se pintan: las del diff o, sin los cambios de espacios, las que quedan; con el archivo entero, lo demás.
  const aLaVista = useMemo(() => {
    let a = analizado && ocultar ? { ...analizado, ...sinEspacios(analizado.raw, TOPE_LINEA) } : analizado
    if (a && tengo?.lineas) a = { ...a, raw: entero(a.raw, tengo.lineas, TOPE_LINEA), ancho: tengo.lineas.reduce((m, t) => Math.max(m, Math.min(t.length, 320)), a.ancho) }
    return a
  }, [analizado, ocultar, tengo])

  // data-sintaxis lo pone el servidor si la instalación colorea los diffs: sin él no se pide nada.
  const color = useColor(src, el.dataset.sintaxis && estado.fase === 'listo' ? files[sel] : null)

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
    const estadoVisto = v ? tx('Viewed', 'Visto') : tx('Not viewed', 'Sin ver')
    const quedan = v && abiertas
      ? txn(abiertas, [' It has %s unresolved comment; the diff stays open.', ' It has %s unresolved comments; the diff stays open.'], [' Tiene %s comentario sin resolver; el diff sigue abierto.', ' Tiene %s comentarios sin resolver; el diff sigue abierto.'])
      : ''
    setAnuncio(tx(`${estadoVisto}: ${f.path}. ${n} of ${files.length} viewed.`, `${estadoVisto}: ${f.path}. ${n} de ${files.length} vistos.`) + quedan)
    try {
      await envia(urlMarcar, { path: f.path, seen: v })
    } catch (e) {
      pon(antes || null)
      setPlegados((p) => { const m = { ...p }; delete m[f.path]; return m })
      setAviso(e.message)
      setAnuncio('')
    }
  }
  const vv = {
    puede: vs.puede, n: nVistos, es, marca, sinResolver,
    plegado: (path) => Object.hasOwn(plegados, path), // un archivo puede llamarse «constructor»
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
  // J y K: el archivo sin ver que sigue o precede, sin marcar nada.
  const ultimo = useRef(null)
  ultimo.current = { vis, sel, files, vv, elige }
  useEffect(() => {
    const f = (e) => {
      const salto = e.key === 'J' ? 1 : e.key === 'K' ? -1 : 0
      if ((!salto && (e.key !== 'v' || e.shiftKey)) || e.ctrlKey || e.metaKey || e.altKey || !atajosOn()) return
      if (e.target.closest && e.target.closest('input,textarea,select,[contenteditable],dialog')) return
      const { vis, sel, files, vv, elige } = ultimo.current
      if (salto) {
        if (!vv.puede) return
        e.preventDefault()
        const pos = Math.max(0, vis.indexOf(sel))
        const vuelta = [...vis.slice(pos + 1), ...vis.slice(0, pos)]
        const sig = (salto > 0 ? vuelta : vuelta.reverse()).find((i) => !vv.es(files[i]))
        if (sig !== undefined) elige(sig)
        return
      }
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

  // h y H: el comentario sin resolver que sigue o precede, cambiando de archivo si hace falta.
  const aHilo = useRef(null)
  const visitado = useRef(null)
  const saltaHilo = useRef(null)
  const [pedido, setPedido] = useState(0)
  useEffect(() => {
    const f = (e) => {
      if ((e.key !== 'h' && e.key !== 'H') || e.ctrlKey || e.metaKey || e.altKey || !atajosOn()) return
      if (e.target.closest && e.target.closest('input,textarea,select,[contenteditable],dialog')) return
      e.preventDefault()
      saltaHilo.current?.(e.key === 'h' ? 1 : -1)
    }
    document.addEventListener('keydown', f)
    return () => document.removeEventListener('keydown', f)
  }, [])

  if (estado.fase === 'cargando')
    return (
      <div class="diff plano" aria-busy="true">
        <div class="diff-cargando" role="status">
          <span class="sr">{tx('Loading the diff', 'Cargando el diff')}</span>
          {Array.from({ length: 14 }, (_, i) => <i key={i} />)}
        </div>
      </div>
    )
  if (estado.fase === 'error')
    return (
      <div class="diff plano">
        <Estado error icono="triangle-alert" titulo={tx('Couldn’t load the diff', 'No se pudo cargar el diff')} texto={textoError(estado.st)} iconos={iconos}
          accion={<button type="button" class="btn" onClick={carga}><I n="refresh-cw" iconos={iconos} />{tx('Retry', 'Reintentar')}</button>} />
      </div>
    )
  if (!files.length)
    return (
      <div class="diff plano">
        <Estado icono="file" titulo={tx('This change didn’t touch text files', 'Este cambio no tocó archivos de texto')} texto={tx('There are no lines to compare.', 'No hay líneas que comparar.')} iconos={iconos} />
      </div>
    )

  const d = estado.d
  const label = d.label || {}
  const a = typeof d.added === 'number' ? d.added : files.reduce((s, f) => s + (f.added || 0), 0)
  const r = typeof d.removed === 'number' ? d.removed : files.reduce((s, f) => s + (f.removed || 0), 0)
  const rango = label.rango || (numero ? '@' + numero : '')
  // Lo que jighub no puede enseñar línea a línea se dice arriba, antes de que nadie dé el cambio por revisado.
  const sinComparar = files.filter((f) => !f.diff && (f.truncated || f.gone)).length
  const resumen = (
    <>
      <b>{txn(files.length, ['%s file', '%s files'], ['%s archivo', '%s archivos'])}</b>
      {sinComparar > 0 && <b>{txn(sinComparar, ['%s file not compared', '%s files not compared'], ['%s archivo sin comparar', '%s archivos sin comparar'])}</b>}
      <Delta a={a} r={r} />
      {rango && <span class="dl-rango">{rango}</span>}
    </>
  )
  const file = files[sel] || files[0]
  const orden = vis.map((i) => files[i].path)
  saltaHilo.current = (d) => {
    const antes = visitado.current?.path === file.path ? visitado.current : { path: file.path }
    const h = hilo(com.hilos, orden, antes, d)
    if (!h) return window.jighub?.anuncia?.(d > 0 ? tx('No more unresolved comments', 'No hay más comentarios sin resolver') : tx('No earlier unresolved comments', 'No hay comentarios sin resolver antes'))
    visitado.current = h
    aHilo.current = h
    const i = files.findIndex((f) => f.path === h.path)
    if (i !== sel) elige(i)
    else setPedido((n) => n + 1)
  }
  const otroArchivo = (d) => {
    for (let p = vis.indexOf(sel) + d; p >= 0 && p < vis.length; p += d) {
      const f = files[vis[p]]
      if (f.binary || (!f.diff && !f.pending)) continue
      irA.current = d
      elige(vis[p])
      return true
    }
    return false
  }
  return (
    <div class="diff" ref={diff} data-lista={lista ? 'abierta' : undefined}>
      {aviso && <p class="cm-aviso" role="alert"><I n="triangle-alert" iconos={iconos} /><span>{aviso}</span><button type="button" class="boton-icono" aria-label={tx('Close the notice', 'Cerrar el aviso')} onClick={() => setAviso('')}><I n="x" iconos={iconos} /></button></p>}
      {cs.faltan && !faltanVisto && <p class="cm-aviso cm-aviso-nota" role="status"><I n="messages-square" iconos={iconos} /><span>{tx('There are too many threads to show here: the oldest ones are missing.', 'Hay demasiados hilos para mostrarlos aquí: faltan los más antiguos.')}</span>{cs.conversacion && <a href={cs.conversacion}>{tx('View the conversation', 'Ver la conversación')}</a>}<button type="button" class="boton-icono" aria-label={tx('Close the notice', 'Cerrar el aviso')} onClick={() => setFaltanVisto(true)}><I n="x" iconos={iconos} /></button></p>}
      {cs.fallo && <p class="cm-aviso" role="alert"><I n="triangle-alert" iconos={iconos} /><span>{cs.fallo}</span><button type="button" class="btn btn-fantasma btn-pequeno" onClick={recarga}>{tx('Retry', 'Reintentar')}</button></p>}
      <div class="sr" role="status">{anuncio}</div>
      <PanelRevision com={com} base={base} tx={numero} />
      <Lista files={files} vis={vis} sel={sel} onSel={elige} filtro={filtro} setFiltro={setFiltro} resumen={resumen} uid={uid} iconos={iconos}
        cierra={() => setLista(false)} vv={vv}
        orden={urlRes ? { puesto: urgentes, pon: setUrgentes, fallo: res.fallo } : null}
        carpetas={{ puesto: carpetas, pon: ponCarpetas, plegadas, alterna: alternaCarpeta }}
        mios={nMios > 0 && nMios < files.length ? { n: nMios, solo: soloMios, pon: setSoloMios } : null} />
      <Vista key={sel} ver={el.dataset.verArchivo || ''} verAntes={el.dataset.verAntes || ''} deshacer={el.dataset.deshacer || ''} traer={el.dataset.traer || ''} file={file} fi={sel} analizado={aLaVista} ocultar={ocultar} ponOcultar={ponOcultar} todo={todo} color={color} reintenta={() => setPideOtra((n) => n + 1)} abiertos={abiertos[sel] || []} whyTpl={whyTpl} iconos={iconos} uid={uid} com={com} base={base} tx={numero} simbolos={el.dataset.simbolos || ''} analisis={el.dataset.analisis || ''}
        irA={irA} otroArchivo={otroArchivo}
        aHilo={aHilo} hilos={{ n: hilosAbiertos(com.hilos, orden).length, pedido, salta: (d) => saltaHilo.current?.(d) }}
        resumen={urlRes ? { puesto: conResumen, pon: ponResumen, datos: res.datos, fallo: res.fallo, filtra: (t) => { setFiltro(t); setLista(true) } } : null}
        recuerdoSrc={m} muestraLista={() => setLista(true)} vv={vv} modo={modo} ponModo={ponModo}
        enlace={enlace && enlace.path === file.path ? enlace : null} enlaceHecho={() => { m.hecho = window.location.hash; setEnlace(null) }}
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
