// Tablero de tarjetas (issues y tableros de planificación). Lee {modo, grupo, mover, columnas, tarjetas, puede} del atributo data-datos que deja el servidor
// (no de un <script> JSON: htmx quita los <script> de lo que trae al navegar, y el tablero se quedaba sin datos),
// pinta las columnas y deja mover una tarjeta de tres maneras que llaman a lo mismo:
//  - Arrastrar con ratón o lápiz (desde cualquier parte de la tarjeta) o con el dedo (desde el asa: el resto de la tarjeta se desplaza
//    como siempre). Va con eventos de puntero; el arrastre nativo de HTML5 no funciona con el dedo.
//  - El botón «Mover» de cada tarjeta, que abre un diálogo con subir, bajar y las columnas (teclado y táctil).
//  - Alt con las flechas.
// Mueve primero en pantalla y confirma con el servidor (POST {mover}/{id}/mover con {col, grupo}); si falla, vuelve atrás.
// Si el servidor dice «ordena» (los tableros de planificación), la tarjeta también se reordena dentro de su columna y el cuerpo lleva
// {antes, despues}: la tarjeta que debe quedar justo después o justo antes. El servidor calcula la posición entre ese vecino y el
// siguiente, así dos personas moviendo a la vez no se pisan.
// En los tableros de planificación, una columna puede tener límite (c.limite; c.fuera son los ítems que el filtro no enseña) y
// quien puede añadir tiene «Añadir aquí» en cada una (datos.nuevo).
// En pantallas estrechas se ve una columna cada vez: las pestañas de arriba cambian de columna (o se desliza) y aceptan que se suelte
// una tarjeta sobre ellas.
import { render } from 'preact'
import { useState, useRef, useEffect } from 'preact/hooks'

// En la tabla de un tablero de planificación, la edición en la celda va por htmx; esta isla (que también se descarga ahí, con un
// <div hidden data-island="tablero">) dice en voz alta cómo salió: «Guardado.» o el motivo del rechazo, en [data-tb-estado].
function digo(texto, fallo) {
  const el = document.querySelector('[data-tb-estado]')
  if (!el) return
  el.textContent = texto
  el.classList.toggle('tb-fallo', !!fallo)
}
document.addEventListener('htmx:afterRequest', (e) => {
  const el = e.detail.elt
  if (!(el instanceof Element) || !el.matches('[data-celda]')) return
  if (!e.detail.successful) {
    const msg = (e.detail.xhr && e.detail.xhr.responseText) || ''
    return digo(msg && msg.length < 300 ? msg : 'No se pudo guardar.', true)
  }
  digo('Guardado.', false)
  // El punto de color sigue al valor elegido.
  const punto = el.querySelector('.etq-punto circle')
  const sel = el.querySelector('select')
  if (punto && sel) {
    const color = sel.selectedOptions[0]?.dataset.color
    punto.setAttribute('fill', color ? '#' + color : 'none')
  }
  // Si la tabla está agrupada u ordenada por este campo, la fila ya no está en su sitio: se vuelve a pedir la página.
  if (el.hasAttribute('data-recarga')) window.htmx.ajax('GET', location.href, { target: 'body', swap: 'morph:innerHTML' })
})
// Cambiar varios a la vez: la barra (#tb-lote) enseña solo el valor que pide la acción elegida.
function muestraValorLote() {
  const form = document.getElementById('tb-lote')
  if (!form) return
  const accion = form.querySelector('select[name=accion]').value
  form.querySelectorAll('[data-lote]').forEach((v) => {
    const si = v.dataset.lote.split(' ').includes(accion)
    v.hidden = !si
    v.querySelectorAll('input, select').forEach((c) => (c.disabled = !si))
  })
}
const marcas = () => [...document.querySelectorAll('input[name=i][form=tb-lote]')]
document.addEventListener('change', (e) => {
  const t = e.target
  if (!(t instanceof Element)) return
  if (t.matches('[data-tb-todos]')) marcas().forEach((c) => (c.checked = t.checked))
  else if (t.matches('#tb-lote select[name=accion]')) muestraValorLote()
})
// «Quitar la selección» vacía también el formulario: se vuelven a esconder los valores y se desmarca «todos».
document.addEventListener('reset', (e) => {
  if (e.target.id !== 'tb-lote') return
  setTimeout(() => {
    muestraValorLote()
    const todos = document.querySelector('[data-tb-todos]')
    if (todos) todos.checked = false
  })
})
// «x» marca o desmarca el ítem (fila o tarjeta) que tiene el foco, como en la lista de issues.
document.addEventListener('keydown', (e) => {
  if (e.key !== 'x' || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || window.jighub?.atajos?.() === false) return
  const t = e.target
  if (!(t instanceof Element) || t.closest('textarea, select, input:not([type=checkbox]), [popover], dialog')) return
  const casilla = t.closest('.tbl-fila, .tab-tarjeta')?.querySelector('input[name=i][form=tb-lote]')
  if (!casilla) return
  e.preventDefault()
  casilla.checked = !casilla.checked
})
document.addEventListener('htmx:afterSettle', muestraValorLote)
// El menú de una fila es un popover: se cierra al enviar cualquiera de sus formularios.
document.addEventListener('submit', (e) => e.target.closest?.('[popover]')?.hidePopover(), true)

// Reordenar las filas de la tabla en el orden manual (la tabla trae data-tb-orden solo cuando se puede): arrastrando el asa, con
// las flechas sobre ella o con «Subir» y «Bajar» del menú de la fila. Solo dentro del mismo grupo.
const hermanas = (fila) => [...fila.parentElement.querySelectorAll(':scope > tr[data-fila]')]
let colaFilas = Promise.resolve()

// antes es la fila delante de la que queda; null, al final del grupo.
function colocaFila(fila, antes) {
  const tabla = fila.closest('[data-tb-orden]')
  const otras = hermanas(fila).filter((x) => x !== fila)
  const siguiente = hermanas(fila)[hermanas(fila).indexOf(fila) + 1] || null
  if (!tabla || antes === fila || antes === siguiente || !otras.length) return
  const ultima = otras[otras.length - 1]
  const cuerpo = antes ? { antes: antes.dataset.fila } : { despues: ultima.dataset.fila }
  const foco = fila.contains(document.activeElement)
  if (antes) antes.before(fila)
  else ultima.after(fila)
  if (foco) fila.querySelector('[data-tb-asa]')?.focus()
  const lista = hermanas(fila)
  const dicho = `${fila.dataset.nombre}: posición ${lista.indexOf(fila) + 1} de ${lista.length}`
  // De una en una: cada movimiento se apoya en el anterior.
  colaFilas = colaFilas.then(async () => {
    try {
      const r = await fetch(`${tabla.dataset.tbOrden}/${fila.dataset.fila}/mover`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify(cuerpo),
      })
      if (!r.ok) throw new Error((await r.json().catch(() => ({}))).error || 'No se pudo mover')
      digo(dicho)
    } catch (e) {
      // Se vuelve a pedir la página: así se ve el orden que de verdad quedó.
      await window.htmx.ajax('GET', location.href, { target: 'body', swap: 'morph:innerHTML' })
      digo(`No se pudo mover: ${e.message}`, true)
    }
  })
}

function subeOBaja(fila, d) {
  const lista = hermanas(fila)
  const i = lista.indexOf(fila) + d
  if (i < 0 || i >= lista.length) return
  colocaFila(fila, d < 0 ? lista[i] : lista[i + 1] || null)
}

const filaMovible = (el) => (el instanceof Element ? el.closest('[data-tb-orden] tr[data-fila]') : null)

document.addEventListener('keydown', (e) => {
  if ((e.key !== 'ArrowUp' && e.key !== 'ArrowDown') || e.metaKey || e.ctrlKey || e.defaultPrevented) return
  const fila = filaMovible(e.target)
  // Las flechas solas valen en el asa; en el resto de la fila, con Alt y fuera de los campos.
  if (!fila || !(e.target.closest('[data-tb-asa]') || (e.altKey && !e.target.closest('input, select, textarea, [popover]')))) return
  e.preventDefault()
  subeOBaja(fila, e.key === 'ArrowUp' ? -1 : 1)
})
document.addEventListener('click', (e) => {
  const boton = e.target instanceof Element && e.target.closest('[data-tb-sube], [data-tb-baja]')
  const fila = boton && filaMovible(boton)
  if (!fila) return
  boton.closest('[popover]')?.hidePopover()
  subeOBaja(fila, boton.matches('[data-tb-sube]') ? -1 : 1)
})
document.addEventListener('pointerdown', (e) => {
  const asa = e.target instanceof Element && e.target.closest('[data-tb-asa]')
  const fila = asa && filaMovible(asa)
  if (!fila || e.button !== 0) return
  e.preventDefault()
  asa.focus()
  let destino
  const limpia = () => hermanas(fila).forEach((x) => x.removeAttribute('data-cae'))
  const mueve = (ev) => {
    if (ev.pointerId !== e.pointerId) return
    fila.setAttribute('data-moviendo', '')
    if (ev.clientY < 60) window.scrollBy(0, -12)
    else if (ev.clientY > window.innerHeight - 60) window.scrollBy(0, 12)
    const lista = hermanas(fila)
    const sobre = lista.find((x) => ev.clientY < x.getBoundingClientRect().top + x.getBoundingClientRect().height / 2) || null
    limpia()
    destino = sobre
    if (sobre) sobre.setAttribute('data-cae', 'antes')
    else lista[lista.length - 1].setAttribute('data-cae', 'despues')
  }
  const acaba = (mover) => {
    window.removeEventListener('pointermove', mueve)
    window.removeEventListener('pointerup', arriba)
    window.removeEventListener('pointercancel', cancela)
    window.removeEventListener('keydown', escape, true)
    limpia()
    fila.removeAttribute('data-moviendo')
    if (mover && destino !== undefined) colocaFila(fila, destino)
  }
  const arriba = (ev) => ev.pointerId === e.pointerId && acaba(true)
  const cancela = (ev) => ev.pointerId === e.pointerId && acaba(false)
  const escape = (ev) => {
    if (ev.key !== 'Escape') return
    ev.preventDefault()
    acaba(false)
  }
  window.addEventListener('pointermove', mueve)
  window.addEventListener('pointerup', arriba)
  window.addEventListener('pointercancel', cancela)
  window.addEventListener('keydown', escape, true)
})

const Punto = ({ color }) => (
  <svg class="etq-punto" viewBox="0 0 8 8" aria-hidden="true"><circle cx="4" cy="4" r="4" fill={'#' + color} /></svg>
)

const Icono = ({ iconos, n }) => (
  <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#${n}`} /></svg>
)

const estrecha = () => window.matchMedia('(max-width: 48rem)').matches

function Tarjeta({ k, iconos, puede, ordena, marca, marcable, arrastrada, onTecla, onPuntero, onMenu }) {
  return (
    <li
      class={'tab-tarjeta' + (k.cerrado ? ' tab-cerrada' : '') + (puede ? ' tab-movible' : '')}
      tabIndex={puede ? -1 : undefined}
      data-tarjeta={k.id}
      data-marca={marca}
      data-arrastrando={arrastrada ? '' : undefined}
      aria-keyshortcuts={puede ? (ordena ? 'Alt+ArrowUp Alt+ArrowDown Alt+ArrowLeft Alt+ArrowRight' : 'Alt+ArrowLeft Alt+ArrowRight') : undefined}
      onKeyDown={(e) => onTecla(k, e)}
      onPointerDown={puede ? (e) => onPuntero(k, e) : undefined}
      onDragStart={(e) => e.preventDefault()}
    >
      <div class="tab-cab">
        {marcable && (
          <input type="checkbox" class="tab-marca" name="i" value={k.id} form="tb-lote" aria-label={`Marcar ${k.ref} ${k.titulo}`} />
        )}
        {k.href ? (
          <a href={k.href} draggable={false}>
            {k.tipo !== 'borrador' && <span class="mono">{k.ref} </span>}{k.titulo}
          </a>
        ) : (
          <span class="tab-titulo">{k.tipo !== 'borrador' && <span class="mono">{k.ref} </span>}{k.titulo}</span>
        )}
        {puede && (
          <span class="tab-mandos">
            <span class="tab-asa" aria-hidden="true" title="Arrastrar"><Icono iconos={iconos} n="grip-vertical" /></span>
            <button type="button" class="boton-icono tab-menu" data-mover aria-haspopup="dialog" aria-label={`Mover ${k.ref}`} title="Mover" onClick={() => onMenu(k.id)}>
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
        {k.tipo !== 'issue' && <span class="com-rol">{k.tipo}</span>}
        {k.bloqueadores > 0 && <span class="tab-bloq">Bloqueado por {k.bloqueadores}</span>}
        {k.subTotal > 0 && <span class="num" title="sub-issues cerrados">{k.subCerrados}/{k.subTotal} sub-issues</span>}
        {k.motivo && <span>{k.motivo}</span>}
        {k.hito && <span>{k.hito}</span>}
        {k.comentarios > 0 && <span>{k.comentarios} {k.comentarios === 1 ? 'comentario' : 'comentarios'}</span>}
        {(k.extras || []).map((x) => <span key={x}>{x}</span>)}
        {(k.asignados || []).length > 0 && <span>{k.asignados.map((a, i) => (k.agentes[i] ? a + ' (agente)' : a)).join(', ')}</span>}
      </div>
    </li>
  )
}

// Cuántos ítems tiene la columna, se vean o no, y si pasa su límite (avisa; no impide nada).
const enTotal = (c, lista) => lista.length + (c.resto || 0) + (c.fuera || 0)
// Lo que suman las tarjetas de la columna, contando las que el tope no pinta. Se redondea por los decimales de un campo numérico.
const sumaPuntos = (c, lista) => Math.round(lista.reduce((n, k) => n + (k.puntos || 0), c.puntosResto || 0) * 100) / 100
const pasa = (c, lista) => !!c.limite && enTotal(c, lista) > c.limite

// Tras «Añadir aquí» se recarga la página; esto recuerda en qué columna se estaba.
const RECUERDO = 'tablero-anadido'

// «Añadir aquí»: un issue o un borrador que nace en la columna. Es un formulario corriente; se envía con fetch para que un
// rechazo (permiso, límites de escritura, plantilla obligatoria) se diga ahí sin perder lo escrito.
function Nuevo({ c, grupo, nuevo }) {
  const [fallo, setFallo] = useState('')
  const [enviando, setEnviando] = useState(false)
  const enviar = async (e) => {
    e.preventDefault()
    if (enviando) return
    setEnviando(true)
    setFallo('')
    try {
      const r = await fetch(nuevo.accion, { method: 'POST', headers: { Accept: 'application/json' }, credentials: 'same-origin', body: new URLSearchParams(new FormData(e.target)) })
      if (!r.ok) {
        const m = await r.json().catch(() => ({}))
        throw new Error(m.error || 'No se pudo añadir')
      }
      sessionStorage.setItem(RECUERDO, JSON.stringify({ col: c.id, titulo: c.titulo }))
      location.reload()
    } catch (err) {
      setFallo(err.message)
      setEnviando(false)
    }
  }
  return (
    <details class="tab-nuevo">
      <summary aria-label={`Añadir aquí, en ${c.titulo}`}>Añadir aquí</summary>
      <form method="post" action={nuevo.accion} onSubmit={enviar}>
        <input type="hidden" name="campo" value={grupo} />
        <input type="hidden" name="columna" value={c.id} />
        <input type="hidden" name="volver" value={nuevo.volver} />
        <label>
          Título
          <input class="entrada" name="titulo" type="text" required maxLength={200} autocomplete="off" />
        </label>
        <label>
          Crear como
          <select class="entrada" name="proyecto">
            <option value="">Borrador</option>
            {(nuevo.proyectos || []).map((p) => <option key={p} value={p}>Issue en {p}</option>)}
          </select>
        </label>
        {fallo && <p class="tab-error" role="alert">{fallo}</p>}
        <button class="btn btn-secundario" type="submit" disabled={enviando}>Añadir</button>
      </form>
    </details>
  )
}

// El diálogo de «Mover»: el mismo movimiento que el arrastre, con botones.
function Mover({ k, cols, ordena, pos, onElegir, onOrden, onCerrar }) {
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
          <h2 id="tab-dialogo-t">Mover {k.tipo === 'borrador' ? 'el borrador' : k.ref}</h2>
          <p class="tab-dialogo-titulo">{k.titulo}</p>
          {ordena && (
            <div class="tab-dialogo-orden">
              <button type="button" class="btn btn-secundario" disabled={pos.n <= 1} onClick={() => onOrden(k, -1, '[data-mover]')}>Subir</button>
              <button type="button" class="btn btn-secundario" disabled={pos.n >= pos.de} onClick={() => onOrden(k, 1, '[data-mover]')}>Bajar</button>
              <span class="tab-dialogo-pos num">posición {pos.n} de {pos.de}</span>
            </div>
          )}
          <h3>Pasar a</h3>
          <ul>
            {cols.map((c) => (
              <li key={c.id}>
                <button type="button" class="tab-destino" disabled={c.id === k.col} onClick={() => onElegir(k, c.id)}>
                  <span>{c.titulo}</span>{c.id === k.col && <span class="tab-actual">donde está</span>}
                </button>
              </li>
            ))}
          </ul>
          <p class="tab-dialogo-teclas">Con el teclado, sobre la tarjeta: Alt y las flechas.</p>
          <button type="button" class="btn btn-fantasma" onClick={onCerrar}>Cancelar</button>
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
  // La tarjeta que se arrastra y dónde caería: {col, antes, pestana}; antes es el id de la que le seguirá, o null para el final.
  const [arrastre, setArrastre] = useState(null)
  const [destino, setDestino] = useState(null)
  const [vista, setVista] = useState(() => (datos.columnas[0] || {}).id)
  const raiz = useRef(null)
  const cols = useRef(null)
  const ordena = !!datos.ordena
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

  // Coloca la tarjeta id en la columna col, justo antes de la tarjeta «antes» (o al final de la columna si es null).
  const colocar = async (id, col, antes, foco) => {
    const previa = tarjetas
    const t = previa.find((x) => x.id === id)
    if (!t || (!ordena && t.col === col)) return
    const resto = previa.filter((x) => x.id !== id)
    let i = antes ? resto.findIndex((x) => x.id === antes) : -1
    let despues = ''
    if (i < 0) {
      antes = null
      let ult = -1
      resto.forEach((x, j) => { if (x.col === col) ult = j })
      i = ult < 0 ? resto.length : ult + 1
      if (ult >= 0) despues = resto[ult].id
    }
    const nueva = [...resto.slice(0, i), { ...t, col }, ...resto.slice(i)]
    const ids = (l) => columna(l, col).map((x) => x.id).join()
    if (t.col === col && ids(nueva) === ids(previa)) return
    if (foco !== undefined) devuelveFoco.current = { id, sel: foco }
    setError('')
    setTarjetas(nueva)
    const titulo = datos.columnas.find((c) => c.id === col)?.titulo ?? 'sin columna'
    const lugar = columna(nueva, col)
    const cuerpo = { grupo: datos.grupo || '' }
    if (t.col !== col) cuerpo.col = col
    if (ordena) { cuerpo.antes = antes || ''; cuerpo.despues = despues }
    else cuerpo.col = col
    try {
      const r = await fetch(`${datos.mover}/${id}/mover`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        credentials: 'same-origin',
        body: JSON.stringify(cuerpo),
      })
      if (!r.ok) {
        const m = await r.json().catch(() => ({}))
        throw new Error(m.error || 'No se pudo mover')
      }
      const n = lugar.findIndex((x) => x.id === id) + 1
      const nombre = t.tipo === 'borrador' ? 'Borrador' : t.ref
      const c = datos.columnas.find((x) => x.id === col)
      const limite = c && t.col !== col && pasa(c, lugar) ? `. ${titulo} pasa su límite: ${enTotal(c, lugar)} de ${c.limite}` : ''
      setEstado((ordena ? `${nombre} en ${titulo}, posición ${n} de ${lugar.length}` : `${nombre} movido a ${titulo}`) + limite)
    } catch (e) {
      if (foco !== undefined) devuelveFoco.current = { id, sel: foco }
      setTarjetas(previa)
      setEstado('')
      setError(`No se pudo mover ${t.ref}: ${e.message}`)
    }
  }

  const mover = (id, col, foco) => colocar(id, col, null, foco)

  // Subir (-1) o bajar (1) una tarjeta dentro de su columna.
  const orden = (k, d, foco) => {
    setMenu(null)
    const lista = columna(tarjetas, k.col)
    const i = lista.findIndex((x) => x.id === k.id)
    const j = i + d
    if (j < 0 || j >= lista.length) {
      setEstado(`${k.ref} ya es la ${d < 0 ? 'primera' : 'última'} de su columna`)
      return
    }
    // Subir: antes de la que tenía encima. Bajar: antes de la que viene después de la de abajo (o al final).
    colocar(k.id, k.col, d < 0 ? lista[j].id : (lista[j + 1] ? lista[j + 1].id : null), foco)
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

  // Alt + flechas: arriba y abajo reordenan; izquierda y derecha pasan la tarjeta a la columna vecina.
  const tecla = (k, e) => {
    if (!datos.puede || !e.altKey || e.ctrlKey || e.metaKey || e.shiftKey) return
    if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      if (!ordena) return
      e.preventDefault()
      orden(k, e.key === 'ArrowUp' ? -1 : 1, '')
    } else if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault()
      const i = datos.columnas.findIndex((c) => c.id === k.col)
      const c = datos.columnas[i + (e.key === 'ArrowLeft' ? -1 : 1)]
      if (c) mover(k.id, c.id, '')
      else setEstado(`${k.ref} ya está en la ${e.key === 'ArrowLeft' ? 'primera' : 'última'} columna`)
    }
  }

  // Dónde caería la tarjeta id si se soltara en (x, y): sobre una pestaña, al final de esa columna; sobre una columna, antes de la
  // primera tarjeta cuya mitad quede por debajo del puntero.
  const bajoPuntero = (id, x, y) => {
    const hit = document.elementFromPoint(x, y)
    if (!hit || !raiz.current.contains(hit)) return null
    const pestana = hit.closest('[data-col-destino]')
    if (pestana) return { col: pestana.dataset.colDestino, antes: null, pestana: true }
    const sec = hit.closest('section[data-col]')
    if (!sec) return null
    let antes = null
    if (ordena) {
      for (const li of sec.querySelectorAll('li[data-tarjeta]')) {
        if (li.dataset.tarjeta === id) continue
        const r = li.getBoundingClientRect()
        if (y < r.top + r.height / 2) { antes = li.dataset.tarjeta; break }
      }
    }
    return { col: sec.dataset.col, antes }
  }

  ahora.current = { colocar, bajoPuntero }

  // Recién añadida desde una columna: se vuelve a ella y se dice.
  useEffect(() => {
    let r
    try { r = JSON.parse(sessionStorage.getItem(RECUERDO)) } catch { r = null }
    if (!r) return
    sessionStorage.removeItem(RECUERDO)
    irA(r.col)
    setEstado(`Añadido a ${r.titulo}`)
  }, [])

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
    if (ev.target.closest('button, input') || (ev.pointerType === 'touch' && !asa)) return
    const li = ev.currentTarget
    const x0 = ev.clientX, y0 = ev.clientY
    let x = x0, y = y0, fantasma = null, caja = null, cuadro = 0, dest = null

    const situa = () => {
      fantasma.style.transform = `translate(${x - x0}px, ${y - y0}px)`
      dest = ahora.current.bajoPuntero(k.id, x, y)
      setDestino((d) => (d?.col === dest?.col && d?.antes === dest?.antes && d?.pestana === dest?.pestana ? d : dest))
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
      fantasma.removeAttribute('data-marca')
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
      if (soltar && dest) ahora.current.colocar(k.id, dest.col, dest.antes)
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

  const marcaDe = (k, lista) => {
    if (!ordena || arrastre === null || !destino || destino.pestana || destino.col !== k.col || k.id === arrastre) return undefined
    if (destino.antes === k.id) return 'antes'
    if (destino.antes === null) {
      const vis = lista.filter((x) => x.id !== arrastre)
      if (vis.length && vis[vis.length - 1].id === k.id) return 'despues'
    }
    return undefined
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
  const enColumna = enMenu ? columna(tarjetas, enMenu.col) : []

  return (
    <div ref={raiz}>
      {error && <p class="tab-error" role="alert">{error}</p>}
      <p class="tab-estado" role="status" aria-live="polite">{estado}</p>
      <nav class="tab-pestanas" aria-label="Columnas">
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
            {pasa(c, columna(tarjetas, c.id)) && <span class="tab-pasado">sobre el límite</span>}
          </button>
        ))}
      </nav>
      <div class="tab-cols" ref={cols} onScroll={alDesplazar}>
        {datos.columnas.map((c) => {
          const lista = columna(tarjetas, c.id)
          return (
            <section class={'tab-col' + (destino && !destino.pestana && destino.col === c.id ? ' tab-col-sobre' : '')} key={c.id} data-col={c.id} aria-label={c.titulo}>
              <h2>{c.titulo} <span class="tab-n">{lista.length + (c.resto || 0)}</span></h2>
              {datos.unidad && <p class="tab-ayuda">{datos.unidad}: {sumaPuntos(c, lista)}</p>}
              {c.ayuda && <p class="tab-ayuda">{c.ayuda}</p>}
              {c.limite > 0 && (
                <p class={'tab-ayuda' + (pasa(c, lista) ? ' tab-pasado' : '')}>
                  {pasa(c, lista) ? 'Pasa el límite: ' : 'Límite: '}{enTotal(c, lista)} de {c.limite}
                </p>
              )}
              <ul>
                {lista.map((k) => (
                  <Tarjeta
                    key={k.id}
                    k={k}
                    iconos={iconos}
                    puede={datos.puede}
                    ordena={ordena}
                    marcable={!!datos.marca}
                    marca={marcaDe(k, lista)}
                    arrastrada={arrastre === k.id}
                    onTecla={tecla}
                    onPuntero={puntero}
                    onMenu={setMenu}
                  />
                ))}
              </ul>
              {c.resto > 0 && (
                <p class="tab-ayuda">
                  Se muestran {lista.length} de {lista.length + c.resto}.{' '}
                  {c.mas && <a href={c.mas}>Mostrar más</a>}{c.mas && c.todas && ' · '}{c.todas && <a href={c.todas}>Ver todas en la lista</a>}
                  {!c.mas && !c.todas && 'Filtra para ver el resto.'}
                </p>
              )}
              {datos.nuevo && <Nuevo c={c} grupo={datos.grupo} nuevo={datos.nuevo} />}
            </section>
          )
        })}
      </div>
      {datos.puede && (
        <Mover
          k={enMenu}
          cols={datos.columnas}
          ordena={ordena}
          pos={{ n: enMenu ? enColumna.findIndex((x) => x.id === enMenu.id) + 1 : 0, de: enColumna.length }}
          onElegir={elegir}
          onOrden={orden}
          onCerrar={() => setMenu(null)}
        />
      )}
    </div>
  )
}

export function montar(el) {
  muestraValorLote()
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
