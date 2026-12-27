// Paleta ⌘K: ir a cualquier proyecto, archivo, @N, issue, persona o destino de la cabecera desde cualquier pantalla. El servidor
// (internal/web/paleta.go) responde grupos ya ordenados {g: [{k, t, p, n: [{t, s, h, i, m, p}]}], vis, nota}; esta isla añade los
// destinos («Ir a») y lo visitado hace poco (lo anota shell.js), navega con el teclado y abre el enlace.
// shell.js la descarga en un rato libre tras cargar la página, para que ⌘K no espere, y la monta al pedirla.
import { render } from 'preact'
import { useState, useEffect, useLayoutEffect, useRef, useMemo } from 'preact/hooks'
import { troncoDe } from '../js/tronco-de.js'
import { tx, txn } from '../js/idioma.js'

const ESPERA = 80 // ms entre la última tecla y la petición
const MAX_IR = 15 // destinos que se enseñan al escribir
const SUBE_RECIENTE = 15 // puntos que gana lo visitado hace poco: pasa a un prefijo por delante, no a una coincidencia exacta
const MAC = /Mac|iP(hone|ad|od)/.test(navigator.platform)
const MOD = MAC ? '⌘' : 'Ctrl+'
const llano = (s) => s.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase()

const leeRecientes = (usuario) => {
  try {
    const l = JSON.parse(localStorage.getItem(`jighub:recientes:${usuario}`) || '[]')
    return Array.isArray(l) ? l : []
  } catch {
    return []
  }
}

// Los destinos de la página más los que llegan al abrir (acciones y ajustes), sin repetir, y todos con sus nombres en el otro
// idioma: a son otros nombres y g el grupo. Sin texto solo salen los de la página.
function juntar(destinos, menus, texto) {
  const otro = menus?.n || {}
  const propios = destinos.map((d) => ({ ...d, a: otro[d.t], g: (d.s || '').split(' · ').map((x) => otro[x] || '').join(' ') }))
  if (!texto) return propios
  const ya = new Set(destinos.map((d) => `${d.h}|${d.t}`))
  return propios.concat((menus?.d || []).filter((d) => !ya.has(`${d.h}|${d.t}`)))
}

// Los destinos cuyo nombre o sección contienen todas las palabras (al menos una en el nombre: escribir el proyecto no los saca
// todos), con la misma escala de puntos que el servidor. Vale el nombre en cualquiera de los dos idiomas.
function destinosQue(destinos, q) {
  const todo = llano(q)
  const palabras = todo.split(/\s+/).filter(Boolean)
  if (!palabras.length) return destinos.map((d) => ({ ...d, p: 0 }))
  const out = []
  for (const d of destinos) {
    const nombres = [llano(d.t), llano(d.a || '')]
    const entero = llano(`${d.t} ${d.s || ''} ${d.a || ''} ${d.g || ''}`)
    if (!palabras.some((p) => nombres.some((t) => t.includes(p))) || !palabras.every((p) => entero.includes(p))) continue
    const puntos = (t) => (t === todo ? 95 : t.startsWith(todo) ? 75 : ` ${t}`.includes(` ${todo}`) ? 60 : t.includes(todo) ? 40 : 15)
    out.push({ ...d, p: Math.max(...nombres.map(puntos)) })
  }
  return out.sort((a, b) => b.p - a.p)
}

// componer junta lo del servidor, los destinos y lo reciente en el orden en que se pinta.
function componer({ datos, q, destinos, menus, recientes, buscar, proyecto, conSesion, soloArchivos }) {
  const texto = q.trim()
  const vistas = new Set(recientes.map((r) => r.h))
  const peso = (n) => (n.p || 0) + (vistas.has(n.h) && n.p > 0 ? SUBE_RECIENTE : 0)
  let grupos = (datos?.g || []).map((g) => {
    const n = [...g.n].sort((a, b) => peso(b) - peso(a))
    return { ...g, n, p: g.p < 0 ? g.p : Math.max(...n.map(peso)) }
  })
  const ir = soloArchivos ? [] : destinosQue(juntar(destinos, menus, texto), texto).slice(0, texto ? MAX_IR : undefined)
  if (ir.length) grupos.push({ k: 'ir-a', t: tx('Go to', 'Ir a'), n: ir, p: texto ? ir[0].p : 0 })
  if (texto) grupos.sort((a, b) => b.p - a.p)
  else if (datos?.vis) {
    const aqui = location.pathname
    const n = recientes.filter((r) => r.h !== aqui && datos.vis.includes(r.b) && (!soloArchivos || (r.i === 'file' && r.b === soloArchivos))).slice(0, 5)
    if (n.length) {
      const ya = new Set(n.map((r) => r.h)) // lo que ya está en «Recientes» no se repite debajo
      grupos = grupos.map((g) => ({ ...g, n: g.n.filter((x) => !ya.has(x.h)) })).filter((g) => g.n.length)
      grupos.unshift({ k: 'recientes', t: tx('Recent', 'Recientes'), n })
    }
  }
  // Las búsquedas que no caben en la paleta. Van al final y no cuentan como resultados (extra).
  if (texto && !soloArchivos && !/^[@#]|^\d+$/.test(texto)) {
    const c = encodeURIComponent(texto)
    const n = []
    if (!proyecto) n.push({ t: tx(`See all results for “${texto}”`, `Ver todos los resultados de «${texto}»`), h: `${buscar}?q=${c}`, i: 'search' })
    else if (texto.length >= 3) n.push({ t: tx(`Who added or removed “${texto}”`, `Quién añadió o quitó «${texto}»`), h: `${proyecto}/quien-puso?q=${c}`, i: 'history' })
    if (conSesion) {
      n.push({ t: tx(`Search “${texto}” in the code of every project`, `Buscar «${texto}» en el código de todos los proyectos`), h: `/buscar/codigo?q=${c}`, i: 'search' })
      n.push({ t: tx(`Search “${texto}” in the reasons of changes`, `Buscar «${texto}» en los motivos de los cambios`), h: `/buscar/cambios?q=${c}`, i: 'search' })
    }
    const mas = n.map((x) => ({ ...x, extra: true }))
    const suyo = grupos.find((g) => g.k === 'texto') // el servidor ya trae un grupo «Buscar»: un solo encabezado
    if (suyo) suyo.n = [...suyo.n, ...mas]
    else if (mas.length) grupos.push({ k: 'todos', t: tx('Search', 'Buscar'), n: mas })
  }
  let i = 0
  const items = []
  grupos = grupos.map((g) => ({ ...g, n: g.n.map((n) => (items.push(n), { ...n, idx: i++ })) }))
  return { grupos, items }
}

const I = ({ n, iconos }) => (
  <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#${n}`} /></svg>
)

// Pone en negrita el trozo que coincide con alguna palabra buscada.
function Marca({ t, q }) {
  const palabras = llano(q).split(/\s+/).filter((p) => p && !p.includes(':'))
  const bajo = llano(t)
  if (bajo.length !== t.length) return t
  for (const p of palabras) {
    const i = bajo.indexOf(p)
    if (i >= 0) return <>{t.slice(0, i)}<b>{t.slice(i, i + p.length)}</b>{t.slice(i + p.length)}</>
  }
  return t
}

function Paleta({ el }) {
  const { proyecto, usuario, buscar, iconos } = el.dataset
  const destinos = useMemo(() => JSON.parse(el.dataset.destinos || '[]'), [el.dataset.destinos])
  const dlg = useRef(null)
  const campo = useRef(null)
  const lista = useRef(null)
  const [abierta, setAbierta] = useState(el.dataset.abrir === '1')
  const [solo, setSolo] = useState(el.dataset.solo || '') // 'archivos': «Ir a un archivo» (tecla t)
  const [q, setQ] = useState('')
  const [datos, setDatos] = useState(null) // la última respuesta, con su consulta en datos.q
  const [fallo, setFallo] = useState('') // la consulta que no se pudo buscar
  const [intento, setIntento] = useState(0)
  const [sel, setSel] = useState(0)
  const [recientes, setRecientes] = useState([])
  const [menus, setMenus] = useState(null) // acciones, ajustes y nombres en el otro idioma
  const memoria = useRef(new Map())
  const movida = useRef(false) // se eligió una opción con las flechas o el ratón
  const espera = useRef(null) // ↵ pulsado antes de que llegara la respuesta

  // abrir y cerrar con ⌘K / Ctrl+K y con el evento que dispara el botón de la barra
  useEffect(() => {
    const abre = (e) => (setSolo(e.detail?.solo || ''), setAbierta(true))
    const tecla = (e) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && e.key.toLowerCase() === 'k') {
        e.preventDefault()
        setSolo('')
        setAbierta((a) => !a)
      }
    }
    el.addEventListener('jighub:paleta', abre)
    document.addEventListener('keydown', tecla)
    delete el.dataset.abrir
    return () => {
      el.removeEventListener('jighub:paleta', abre)
      document.removeEventListener('keydown', tecla)
    }
  }, [])

  // antes de pintar: el campo tiene el foco en cuanto existe y no se pierde lo que se teclea nada más pulsar ⌘K
  useLayoutEffect(() => {
    const d = dlg.current
    if (abierta) {
      if (!d.open) d.showModal()
      campo.current.focus()
      setRecientes(leeRecientes(usuario))
      setIntento((n) => n + 1)
      return
    }
    if (d.open) d.close()
    // se olvida al cerrar, no al abrir: lo tecleado nada más abrir no se pierde
    memoria.current.clear()
    espera.current = null
    setSolo('')
    setQ('')
    setDatos(null)
    setFallo('')
    setSel(0)
  }, [abierta])

  // las acciones y los ajustes se piden una vez cada vez que se abre: las páginas no los llevan
  useEffect(() => {
    if (!abierta || solo) return
    const ac = new AbortController()
    const url = `/paleta?${new URLSearchParams({ solo: 'menus', en: (proyecto || '').slice(1), aqui: location.pathname })}`
    fetch(url, { headers: { Accept: 'application/json' }, credentials: 'same-origin', signal: ac.signal })
      .then((r) => (r.ok ? r.json() : null))
      .then((j) => j && setMenus(j))
      .catch(() => {}) // sin ellos quedan los destinos de la página
    return () => ac.abort()
  }, [abierta, solo])

  // pedir al servidor, con espera, memoria por consulta y cancelación de la petición anterior
  useEffect(() => {
    if (!abierta || !intento) return
    const clave = q.trim()
    setFallo('')
    const llega = (j) => {
      setDatos(j)
      if (!movida.current) setSel(0) // quien ya bajó con las flechas no vuelve arriba al llegar la respuesta
    }
    if (memoria.current.has(clave)) return llega(memoria.current.get(clave))
    const ac = new AbortController()
    const t = setTimeout(async () => {
      try {
        const rec = [...new Set(leeRecientes(usuario).map((r) => r.b).filter(Boolean))].slice(0, 12)
        const url = `/paleta?${new URLSearchParams({ q: clave, en: (proyecto || '').slice(1), rec: rec.join(','), ...(solo && { solo }), ...(solo && { tronco: troncoDe(location.pathname, location.search, proyecto) }) })}`
        const r = await fetch(url, { headers: { Accept: 'application/json' }, credentials: 'same-origin', signal: ac.signal })
        if (!r.ok) throw new Error(String(r.status))
        const j = { ...(await r.json()), q: clave }
        memoria.current.set(clave, j)
        llega(j)
      } catch (e) {
        if (e.name === 'AbortError') return
        espera.current = null
        setFallo(clave)
      }
    }, clave ? ESPERA : 0)
    return () => (clearTimeout(t), ac.abort())
  }, [q, intento])

  const texto = q.trim()
  const alDia = datos?.q === texto
  const hayFallo = !alDia && fallo === texto && intento > 0
  const cargando = !alDia && !hayFallo
  const { grupos, items } = useMemo(
    // si la búsqueda falla, lo que había de otra consulta se quita: quedan los destinos, que no dependen del servidor
    () => componer({ datos: hayFallo ? null : datos, q, destinos, menus, recientes, buscar, proyecto, conSesion: !!usuario, soloArchivos: solo && proyecto }),
    [datos, q, destinos, menus, recientes, hayFallo, solo],
  )
  const elegida = Math.min(sel, items.length - 1)

  useEffect(() => {
    const a = lista.current && lista.current.querySelector('[aria-selected="true"]')
    if (a) a.scrollIntoView({ block: 'nearest' })
  }, [elegida, items])

  const ir = (it, nueva) => {
    if (!it) return
    if (nueva) return window.open(it.h, '_blank', 'noopener')
    setAbierta(false)
    const a = document.createElement('a')
    a.href = it.h
    document.body.append(a)
    a.click()
    a.remove()
  }

  useEffect(() => {
    if (!alDia || !espera.current) return
    const { nueva } = espera.current
    espera.current = null
    ir(items[0], nueva)
  }, [datos])

  const mueve = (n) => {
    movida.current = true
    espera.current = null
    setSel(n)
  }

  const teclas = (e) => {
    if (e.isComposing || e.keyCode === 229) return
    const n = items.length
    if (e.key === 'ArrowDown') (e.preventDefault(), n && mueve((elegida + 1) % n))
    else if (e.key === 'ArrowUp') (e.preventDefault(), n && mueve((elegida - 1 + n) % n))
    else if (e.key === 'Home' && !q) (e.preventDefault(), mueve(0))
    else if (e.key === 'End' && !q) (e.preventDefault(), mueve(n - 1))
    else if (e.key === 'Enter') {
      e.preventDefault()
      const nueva = e.metaKey || e.ctrlKey || e.shiftKey
      if (cargando && !movida.current) espera.current = { nueva }
      else ir(items[elegida], nueva)
    }
  }

  const escribe = (v) => {
    setQ(v)
    setSel(0)
    movida.current = false
    espera.current = null
  }

  let aviso = ''
  if (hayFallo) aviso = ''
  else if (alDia && datos.nota) aviso = datos.nota
  else if (alDia && texto && !items.some((it) => !it.extra)) aviso = tx(`Nothing matches “${texto}”.`, `Nada coincide con «${texto}».`)
  else if (cargando && !items.length) aviso = tx('Searching…', 'Buscando…')

  return (
    <dialog ref={dlg} class="paleta" aria-label={solo ? tx('Go to a file', 'Ir a un archivo') : tx('Search or jump', 'Buscar o saltar')} onClose={() => setAbierta(false)} onClick={(e) => e.target === dlg.current && setAbierta(false)}>
      <div class="paleta-caja" data-cargando={cargando ? '' : undefined}>
        <div class="paleta-campo">
          <I n="search" iconos={iconos} />
          <input
            ref={campo}
            type="text"
            role="combobox"
            aria-expanded={items.length > 0}
            aria-controls="paleta-lista"
            aria-autocomplete="list"
            aria-activedescendant={items.length ? `paleta-op-${elegida}` : undefined}
            aria-label={solo ? tx('File name or path', 'Nombre o ruta del archivo') : tx('Project, file, change, issue or person', 'Proyecto, archivo, cambio, issue o persona')}
            placeholder={solo ? tx('Name or path of a file…', 'Nombre o ruta de un archivo…') : tx('Project, file, @12, #45…', 'Proyecto, archivo, @12, #45…')}
            autocomplete="off"
            autocapitalize="off"
            autocorrect="off"
            spellcheck={false}
            enterkeyhint="go"
            value={q}
            onInput={(e) => escribe(e.currentTarget.value)}
            onKeyDown={teclas}
          />
          <button type="button" class="paleta-cerrar" aria-label={tx('Close', 'Cerrar')} onClick={() => setAbierta(false)}>
            <kbd>esc</kbd>
            <span>{tx('Close', 'Cerrar')}</span>
          </button>
        </div>
        {hayFallo && (
          <p class="paleta-fallo" role="alert">
            {tx('Search failed.', 'No se pudo buscar.')}
            <button type="button" class="btn btn-pequeno" onClick={() => (setIntento((n) => n + 1), campo.current.focus())}>{tx('Retry', 'Reintentar')}</button>
          </p>
        )}
        {aviso && <p class="paleta-vacio">{aviso}</p>}
        <div class="paleta-lista" id="paleta-lista" role={items.length ? 'listbox' : undefined} aria-label={items.length ? tx('Results', 'Resultados') : undefined} ref={lista} aria-busy={cargando}>
          {grupos.map((g) => (
            <div class="paleta-grupo" role="group" aria-labelledby={`paleta-g-${g.k}`} key={g.k}>
              <p class="paleta-titulo" role="presentation" id={`paleta-g-${g.k}`}>{g.t}</p>
              {g.n.map((it) => (
                <a
                  key={it.h + it.t}
                  id={`paleta-op-${it.idx}`}
                  role="option"
                  aria-selected={it.idx === elegida}
                  class="paleta-op"
                  href={it.h}
                  tabIndex={-1}
                  onMouseMove={() => elegida !== it.idx && mueve(it.idx)}
                  onClick={(e) => {
                    if (e.metaKey || e.ctrlKey || e.shiftKey) return // el navegador la abre aparte
                    e.preventDefault()
                    ir(it)
                  }}
                >
                  <I n={it.i || 'file'} iconos={iconos} />
                  <span class={it.m ? 'paleta-t paleta-mono' : 'paleta-t'}>
                    <Marca t={it.t} q={texto.replace(/^[@#]/, '')} />
                  </span>
                  {it.s && <span class="paleta-s">{it.s}</span>}
                </a>
              ))}
            </div>
          ))}
        </div>
        <div class="paleta-pie" aria-hidden="true">
          <span><kbd>↑</kbd> <kbd>↓</kbd> {tx('move', 'moverse')}</span>
          <span><kbd>↵</kbd> {tx('open', 'abrir')}</span>
          <span><kbd>{MOD}↵</kbd> {tx('in another tab', 'en otra pestaña')}</span>
          {!solo && <span class="paleta-atajos"><code>@12</code> {tx('change', 'cambio')} <code>#45</code> issue <code>@ana</code> {tx('person', 'persona')}</span>}
        </div>
        <p class="sr" role="status" aria-live="polite">
          {alDia ? aviso || txn(items.length, ['%s result', '%s results'], ['%s resultado', '%s resultados']) : ''}
        </p>
      </div>
    </dialog>
  )
}

export function montar(el) {
  desmontar(el)
  const raiz = document.createElement('div')
  raiz.className = 'paleta-raiz'
  el.replaceChildren(raiz)
  el._raiz = raiz
  render(<Paleta el={el} />, raiz)
}

export function desmontar(el) {
  if (el._raiz) {
    render(null, el._raiz)
    el._raiz = null
  }
}
