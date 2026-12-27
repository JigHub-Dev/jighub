// Tablero de tarjetas de issues. Lee {modo, grupo, mover, columnas, tarjetas, puede} del atributo data-datos que deja el servidor
// (no de un <script> JSON: htmx quita los <script> de lo que trae al navegar, y el tablero se quedaba sin datos),
// pinta las columnas y deja mover una tarjeta de tres maneras que llaman a lo mismo:
//  - Arrastrar con ratón o lápiz (desde cualquier parte de la tarjeta) o con el dedo (desde el asa: el resto de la tarjeta se desplaza
//    como siempre). Va con eventos de puntero; el arrastre nativo de HTML5 no funciona con el dedo.
//  - El botón «Mover» de cada tarjeta, que abre un diálogo con las columnas (teclado y táctil).
//  - Alt con las flechas.
// Mueve primero en pantalla y confirma con el servidor (POST {mover}/{id}/mover con {col, grupo}); si falla, vuelve atrás.
// En pantallas estrechas se ve una columna cada vez: las pestañas de arriba cambian de columna (o se desliza) y aceptan que se suelte
// una tarjeta sobre ellas.
import { render } from 'preact'
import { useState, useRef, useEffect } from 'preact/hooks'
import { tx, txn } from '../js/idioma.js'

const Punto = ({ color }) => (
  <svg class="etq-punto" viewBox="0 0 8 8" aria-hidden="true"><circle cx="4" cy="4" r="4" fill={'#' + color} /></svg>
)

const Icono = ({ iconos, n }) => (
  <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#${n}`} /></svg>
)

const estrecha = () => window.matchMedia('(max-width: 48rem)').matches

function Tarjeta({ k, iconos, puede, arrastrada, onTecla, onPuntero, onMenu }) {
  return (
    <li
      class={'tab-tarjeta' + (k.cerrado ? ' tab-cerrada' : '') + (puede ? ' tab-movible' : '')}
      tabIndex={puede ? -1 : undefined}
      data-tarjeta={k.id}
      data-arrastrando={arrastrada ? '' : undefined}
      aria-keyshortcuts={puede ? 'Alt+ArrowLeft Alt+ArrowRight' : undefined}
      onKeyDown={(e) => onTecla(k, e)}
      onPointerDown={puede ? (e) => onPuntero(k, e) : undefined}
      onDragStart={(e) => e.preventDefault()}
    >
      <div class="tab-cab">
        <a href={k.href} draggable={false}>
          <span class="mono">{k.ref} </span>{k.titulo}
        </a>
        {puede && (
          <span class="tab-mandos">
            <span class="tab-asa" aria-hidden="true" title={tx('Drag', 'Arrastrar')}><Icono iconos={iconos} n="grip-vertical" /></span>
            <button type="button" class="boton-icono tab-menu" data-mover aria-haspopup="dialog" aria-label={tx(`Move ${k.ref}`, `Mover ${k.ref}`)} title={tx('Move', 'Mover')} onClick={() => onMenu(k.id)}>
              <Icono iconos={iconos} n="ellipsis" />
            </button>
          </span>
        )}
      </div>
      {(k.etiquetas || []).length > 0 && (
        <div class="etqs">
          {k.etiquetas.map((n, i) => (
            <span class="etq" key={n}><Punto color={k.colores[i]} /><span>{n}</span></span>
          ))}
        </div>
      )}
      <div class="tab-pie">
        {k.tipo !== 'issue' && <span class="com-rol">{clase(k.tipo)}</span>}
        {k.bloqueadores > 0 && <span class="tab-bloq">{tx('Blocked by', 'Bloqueado por')} {k.bloqueadores}</span>}
        {k.subTotal > 0 && <span class="num" title={tx('sub-issues closed', 'sub-issues cerrados')}>{k.subCerrados}/{k.subTotal} sub-issues</span>}
        {k.motivo && <span>{k.motivo}</span>}
        {k.hito && <span>{k.hito}</span>}
        {k.comentarios > 0 && <span>{txn(k.comentarios, ['%s comment', '%s comments'], ['%s comentario', '%s comentarios'])}</span>}
        {(k.extras || []).map((x) => <span key={x}>{x}</span>)}
        {(k.asignados || []).length > 0 && <span>{k.asignados.map((a, i) => (k.agentes[i] ? tx(`${a} (agent)`, `${a} (agente)`) : a)).join(', ')}</span>}
      </div>
    </li>
  )
}

// La clase de la tarjeta, como se enseña; el valor que manda el servidor no cambia.
const clase = (tipo) => (tipo === 'pregunta' ? tx('question', 'pregunta') : tipo)

// El diálogo de «Mover»: el mismo movimiento que el arrastre, con botones.
function Mover({ k, cols, onElegir, onCerrar }) {
  const ref = useRef(null)
  useEffect(() => {
    const d = ref.current
    if (k && !d.open) d.showModal()
    if (!k && d.open) d.close()
  })
  return (
    <dialog class="tab-dialogo" ref={ref} aria-labelledby="tab-dialogo-t" onClose={onCerrar} onClick={(e) => e.target === e.currentTarget && onCerrar()}>
      {k && (
        <div class="tab-dialogo-cuerpo">
          <h2 id="tab-dialogo-t">{tx(`Move ${k.ref}`, `Mover ${k.ref}`)}</h2>
          <p class="tab-dialogo-titulo">{k.titulo}</p>
          <h3>{tx('Move to', 'Pasar a')}</h3>
          <ul>
            {cols.map((c) => (
              <li key={c.id}>
                <button type="button" class="tab-destino" disabled={c.id === k.col} onClick={() => onElegir(k, c.id)}>
                  <span>{c.titulo}</span>{c.id === k.col && <span class="tab-actual">{tx('where it is', 'donde está')}</span>}
                </button>
              </li>
            ))}
          </ul>
          <p class="tab-dialogo-teclas">{tx('With the keyboard, on the card: Alt and the arrow keys.', 'Con el teclado, sobre la tarjeta: Alt y las flechas.')}</p>
          <button type="button" class="btn btn-fantasma" onClick={onCerrar}>{tx('Cancel', 'Cancelar')}</button>
        </div>
      )}
    </dialog>
  )
}

function Tablero({ datos, iconos }) {
  const [tarjetas, setTarjetas] = useState(datos.tarjetas)
  const [error, setError] = useState('')
  const [estado, setEstado] = useState('')
  const [menu, setMenu] = useState(null)
  // La tarjeta que se arrastra y dónde caería: {col, pestana}.
  const [arrastre, setArrastre] = useState(null)
  const [destino, setDestino] = useState(null)
  const [vista, setVista] = useState(() => (datos.columnas[0] || {}).id)
  const raiz = useRef(null)
  const cols = useRef(null)
  // Lo último que se pintó, para los oyentes de ventana del arrastre.
  const ahora = useRef(null)
  // Al mover una tarjeta se vuelve a crear en otra posición o lista: sin esto el foco caería al <body>. Guarda qué tarjeta
  // y qué control de ella (vacío: el enlace o la tarjeta misma).
  const devuelveFoco = useRef(null)
  const elDe = (id) => [...raiz.current.querySelectorAll('li[data-tarjeta]')].find((li) => li.dataset.tarjeta === String(id))
  useEffect(() => {
    const f = devuelveFoco.current
    if (f === null) return
    devuelveFoco.current = null
    const li = elDe(f.id)
    if (li) ((f.sel && li.querySelector(f.sel)) || li.querySelector('a') || li).focus()
    // La columna se quedó sin tarjetas: a su pestaña.
    else if (f.col !== undefined) raiz.current.querySelector(`.tab-pestanas [data-col-destino="${CSS.escape(f.col)}"]`)?.focus()
  })

  const columna = (lista, col) => lista.filter((k) => k.col === col)

  // Pasa la tarjeta id al final de la columna col.
  const mover = async (id, col, foco) => {
    const previa = tarjetas
    const t = previa.find((x) => x.id === id)
    if (!t || t.col === col) return
    const resto = previa.filter((x) => x.id !== id)
    let ult = -1
    resto.forEach((x, j) => { if (x.col === col) ult = j })
    const i = ult < 0 ? resto.length : ult + 1
    if (foco !== undefined) devuelveFoco.current = { id, sel: foco }
    setError('')
    setTarjetas([...resto.slice(0, i), { ...t, col }, ...resto.slice(i)])
    const titulo = datos.columnas.find((c) => c.id === col)?.titulo ?? tx('no column', 'sin columna')
    try {
      const r = await fetch(`${datos.mover}/${id}/mover`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify({ grupo: datos.grupo || '', col }),
      })
      if (!r.ok) {
        const m = await r.json().catch(() => ({}))
        throw new Error(m.error || tx('Could not move it', 'No se pudo mover'))
      }
      setEstado(tx(`${t.ref} moved to ${titulo}`, `${t.ref} movido a ${titulo}`))
    } catch (e) {
      if (foco !== undefined) devuelveFoco.current = { id, sel: foco }
      setTarjetas(previa)
      setEstado('')
      setError(tx(`Could not move ${t.ref}: ${e.message}`, `No se pudo mover ${t.ref}: ${e.message}`))
    }
  }

  const elegir = (k, col) => {
    setMenu(null)
    // En pantalla estrecha se sigue mirando la misma columna (la tarjeta se va y el aviso dice adónde) y el foco pasa a su
    // vecina; en ancha el foco sigue a la tarjeta.
    if (estrecha()) {
      const lista = columna(tarjetas, k.col)
      const i = lista.findIndex((x) => x.id === k.id)
      const vecina = lista[i + 1] || lista[i - 1]
      devuelveFoco.current = { id: vecina?.id, sel: '[data-mover]', col: k.col }
    }
    mover(k.id, col, estrecha() ? undefined : '[data-mover]')
  }

  // Alt + flechas: izquierda y derecha pasan la tarjeta a la columna vecina.
  const tecla = (k, e) => {
    if (!datos.puede || !e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    if (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight') return
    e.preventDefault()
    const i = datos.columnas.findIndex((c) => c.id === k.col)
    const c = datos.columnas[i + (e.key === 'ArrowLeft' ? -1 : 1)]
    if (c) mover(k.id, c.id, '')
    else if (e.key === 'ArrowLeft') setEstado(tx(`${k.ref} is already in the first column`, `${k.ref} ya está en la primera columna`))
    else setEstado(tx(`${k.ref} is already in the last column`, `${k.ref} ya está en la última columna`))
  }

  // Dónde caería una tarjeta si se soltara en (x, y): sobre una pestaña o sobre una columna.
  const bajoPuntero = (x, y) => {
    const hit = document.elementFromPoint(x, y)
    if (!hit || !raiz.current.contains(hit)) return null
    const pestana = hit.closest('[data-col-destino]')
    if (pestana) return { col: pestana.dataset.colDestino, pestana: true }
    const sec = hit.closest('section[data-col]')
    return sec ? { col: sec.dataset.col } : null
  }

  ahora.current = { mover, bajoPuntero }

  // En pantalla estrecha el aviso se ve (abajo): se retira solo.
  useEffect(() => {
    if (!estado) return
    const t = setTimeout(() => setEstado(''), 6000)
    return () => clearTimeout(t)
  }, [estado])

  // Arrastre con eventos de puntero. Con ratón o lápiz empieza tras moverse 6 px (así el clic en el enlace sigue funcionando); con el
  // dedo solo desde el asa, que no desplaza la página (touch-action: none).
  const puntero = (k, ev) => {
    if (ev.button !== 0 || !ev.isPrimary) return
    const asa = !!ev.target.closest('.tab-asa')
    if (ev.target.closest('button') || (ev.pointerType === 'touch' && !asa)) return
    const li = ev.currentTarget
    const x0 = ev.clientX, y0 = ev.clientY
    let x = x0, y = y0, fantasma = null, caja = null, cuadro = 0, dest = null

    const situa = () => {
      fantasma.style.transform = `translate(${x - x0}px, ${y - y0}px)`
      dest = ahora.current.bajoPuntero(x, y)
      setDestino((d) => (d?.col === dest?.col && d?.pestana === dest?.pestana ? d : dest))
    }
    // Cerca de un borde se desplaza lo que haya que desplazar: las columnas de lado, la columna o la página de arriba abajo.
    const margen = 56
    const empuja = (el, horizontal) => {
      const r = el.getBoundingClientRect()
      const [p, a, b] = horizontal ? [x, Math.max(r.left, 0), Math.min(r.right, innerWidth)] : [y, Math.max(r.top, 0), Math.min(r.bottom, innerHeight)]
      const d = p < a + margen ? -12 : p > b - margen ? 12 : 0
      if (d) horizontal ? (el.scrollLeft += d) : (el.scrollTop += d)
      return !!d
    }
    const desplaza = () => {
      let movido = false
      if (!estrecha()) movido = empuja(cols.current, true)
      const lista = dest && !dest.pestana && cols.current.querySelector(`section[data-col="${dest.col}"] ul`)
      if (lista) movido = empuja(lista, false) || movido
      // La página solo se desplaza mientras quede tablero fuera de la vista (si no, las pestañas bajarían y dejarían de estar bajo el
      // puntero), y nunca con el puntero sobre una pestaña.
      const marco = li.closest('#contenido')
      if (marco && !dest?.pestana) {
        const m = marco.getBoundingClientRect()
        const t = raiz.current.getBoundingClientRect()
        if ((y < m.top + margen && t.top < m.top) || (y > m.bottom - margen && t.bottom > m.bottom)) movido = empuja(marco, false) || movido
      }
      if (movido) situa()
      cuadro = requestAnimationFrame(desplaza)
    }
    const empieza = () => {
      caja = li.getBoundingClientRect()
      fantasma = li.cloneNode(true)
      fantasma.classList.add('tab-fantasma')
      fantasma.removeAttribute('data-tarjeta')
      fantasma.setAttribute('aria-hidden', 'true')
      Object.assign(fantasma.style, { left: caja.left + 'px', top: caja.top + 'px', width: caja.width + 'px' })
      raiz.current.append(fantasma)
      document.documentElement.classList.add('tab-arrastrando')
      getSelection()?.removeAllRanges()
      setArrastre(k.id)
      cuadro = requestAnimationFrame(desplaza)
    }
    const mueve = (e) => {
      if (e.pointerId !== ev.pointerId) return
      x = e.clientX
      y = e.clientY
      if (!fantasma) {
        if (Math.hypot(x - x0, y - y0) < (asa ? 3 : 6)) return
        empieza()
      }
      e.preventDefault()
      situa()
    }
    const fin = (soltar) => {
      window.removeEventListener('pointermove', mueve)
      window.removeEventListener('pointerup', arriba)
      window.removeEventListener('pointercancel', cancela)
      window.removeEventListener('keydown', escape, true)
      if (!fantasma) return
      cancelAnimationFrame(cuadro)
      fantasma.remove()
      document.documentElement.classList.remove('tab-arrastrando')
      setArrastre(null)
      setDestino(null)
      // Soltar sobre el propio enlace dispararía un clic: se descarta el que llegue enseguida.
      const calla = (e) => { e.preventDefault(); e.stopPropagation() }
      window.addEventListener('click', calla, { capture: true, once: true })
      setTimeout(() => window.removeEventListener('click', calla, true), 0)
      if (soltar && dest) ahora.current.mover(k.id, dest.col)
    }
    const arriba = (e) => e.pointerId === ev.pointerId && fin(true)
    const cancela = (e) => e.pointerId === ev.pointerId && fin(false)
    const escape = (e) => {
      if (e.key !== 'Escape' || !fantasma) return
      e.preventDefault()
      e.stopPropagation()
      fin(false)
    }
    window.addEventListener('pointermove', mueve, { passive: false })
    window.addEventListener('pointerup', arriba)
    window.addEventListener('pointercancel', cancela)
    window.addEventListener('keydown', escape, true)
    // Con ratón, sin esto el navegador selecciona texto mientras se arrastra.
    if (ev.pointerType === 'mouse' && !ev.target.closest('a')) ev.preventDefault()
  }

  // La pestaña marcada es la columna que se ve.
  const alDesplazar = () => {
    const el = cols.current
    const secs = [...el.querySelectorAll('section[data-col]')]
    const inicio = el.getBoundingClientRect().left
    let mejor = secs[0]
    for (const s of secs) if (Math.abs(s.getBoundingClientRect().left - inicio) < Math.abs(mejor.getBoundingClientRect().left - inicio)) mejor = s
    if (mejor) setVista(mejor.dataset.col)
  }
  const irA = (col) => {
    const el = cols.current
    const sec = el.querySelector(`section[data-col="${col}"]`)
    if (!sec) return
    const suave = !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    el.scrollTo({ left: el.scrollLeft + sec.getBoundingClientRect().left - el.getBoundingClientRect().left, behavior: suave ? 'smooth' : 'auto' })
    setVista(col)
  }

  const enMenu = menu === null ? null : tarjetas.find((x) => x.id === menu)

  return (
    <div ref={raiz}>
      {error && <p class="tab-error" role="alert">{error}</p>}
      <p class="tab-estado" role="status" aria-live="polite">{estado}</p>
      <nav class="tab-pestanas" aria-label={tx('Columns', 'Columnas')}>
        {datos.columnas.map((c) => (
          <button
            type="button"
            key={c.id}
            aria-current={vista === c.id ? 'true' : undefined}
            data-col-destino={c.id}
            data-sobre={destino?.pestana && destino.col === c.id ? '' : undefined}
            onClick={() => irA(c.id)}
          >
            {c.titulo} <span class="tab-n">{columna(tarjetas, c.id).length + (c.resto || 0)}</span>
          </button>
        ))}
      </nav>
      <div class="tab-cols" ref={cols} onScroll={alDesplazar}>
        {datos.columnas.map((c) => {
          const lista = columna(tarjetas, c.id)
          return (
            <section class={'tab-col' + (destino && !destino.pestana && destino.col === c.id ? ' tab-col-sobre' : '')} key={c.id} data-col={c.id} aria-label={c.titulo}>
              <h2>{c.titulo} <span class="tab-n">{lista.length + (c.resto || 0)}</span></h2>
              {c.ayuda && <p class="tab-ayuda">{c.ayuda}</p>}
              <ul>
                {lista.map((k) => (
                  <Tarjeta
                    key={k.id}
                    k={k}
                    iconos={iconos}
                    puede={datos.puede}
                    arrastrada={arrastre === k.id}
                    onTecla={tecla}
                    onPuntero={puntero}
                    onMenu={setMenu}
                  />
                ))}
              </ul>
              {c.resto > 0 && (
                <p class="tab-ayuda">
                  {tx(`Showing ${lista.length} of ${lista.length + c.resto}.`, `Se muestran ${lista.length} de ${lista.length + c.resto}.`)}{' '}
                  {c.mas && <a href={c.mas}>{tx('Show more', 'Mostrar más')}</a>}{c.mas && c.todas && ' · '}{c.todas && <a href={c.todas}>{tx('See all in the list', 'Ver todas en la lista')}</a>}
                </p>
              )}
            </section>
          )
        })}
      </div>
      {datos.puede && (
        <Mover
          k={enMenu}
          cols={datos.columnas}
          onElegir={elegir}
          onCerrar={() => setMenu(null)}
        />
      )}
    </div>
  )
}

export function montar(el) {
  desmontar(el)
  if (!el.dataset.datos) return
  let datos
  try { datos = JSON.parse(el.dataset.datos) } catch { return }
  const raiz = document.createElement('div')
  el.replaceChildren(raiz)
  el._raiz = raiz
  render(<Tablero datos={datos} iconos={el.dataset.iconos} />, raiz)
}

export function desmontar(el) {
  if (el._raiz) {
    render(null, el._raiz)
    el._raiz = null
  }
}
