// Cambios por celdas (docs/diseno/CAMBIOS-POR-CELDAS.md): un CSV, un TSV o un cuaderno se comparan por filas, celdas y salidas.
// Pide diff.json?celdas=1. Todo lo que llega es texto, que Preact escapa, o una imagen data: que el servidor ya comprobó.
import { Fragment } from 'preact'
import { useState, useEffect } from 'preact/hooks'
import { DeCelda, Viejos } from './comentarios.jsx'

const num = (n) => n.toLocaleString('es')
const cuenta = (n, uno, varios) => (n === 1 ? `1 ${uno}` : `${num(n)} ${varios}`)
const SIGNO = { add: '+', del: '−', mod: '±', mov: '↕' }
const FILA = { add: 'Fila añadida', del: 'Fila quitada', mod: 'Fila cambiada', mov: 'Fila movida' }
const COLUMNA = { add: 'nueva', del: 'quitada', mov: 'movida' }
const CELDA = { add: 'añadida', del: 'quitada', mod: 'cambiada' }
const BLOQUE = { add: 'añadido', del: 'quitado', mod: 'cambiado' }
const TIPO = { code: 'código', markdown: 'texto', raw: 'cruda' }
// El tipo lo escribe el cuaderno: «constructor» no es un tipo de celda.
const tipoDe = (t) => (Object.hasOwn(TIPO, t) ? TIPO[t] : t)

function Resumen({ r, uno, varios }) {
  const p = []
  const g = uno === 'bloque' ? 'o' : 'a' // «bloque añadido», «fila añadida»
  if (r.added) p.push(cuenta(r.added, `${uno} añadid${g}`, `${varios} añadid${g}s`))
  if (r.removed) p.push(cuenta(r.removed, `${uno} quitad${g}`, `${varios} quitad${g}s`))
  if (r.changed) p.push(cuenta(r.changed, `${uno} cambiad${g}`, `${varios} cambiad${g}s`))
  if (r.moved) p.push(cuenta(r.moved, `${uno} movid${g}`, `${varios} movid${g}s`))
  return <p class="cel-resumen">{p.length ? p.join(' · ') : `${g === 'o' ? 'Ningún' : 'Ninguna'} ${uno} cambiad${g}.`}</p>
}

// Los comentarios de una fila o de una celda se anclan por su número y su lado: el de ahora y, si se quitó, el de antes.
const sitio = (a, b) => (b ? { side: 'new', cell: b } : { side: 'old', cell: a })
const clave = (s) => s.side + s.cell

// De los hilos del archivo, los de cada sitio a la vista; los que sobran salen en una lista aparte.
function reparte(hilos, sitios) {
  const en = new Map(sitios.map((s) => [clave(s), []]))
  const sueltos = []
  for (const h of hilos) (en.get(h.side + h.cell) || sueltos).push(h)
  return { en, sueltos }
}

function Comentar({ nombre, iconos, abre }) {
  return (
    <button type="button" class="boton-icono cel-comentar" aria-label={`Comentar la ${nombre}`} title={`Comentar la ${nombre}`} onClick={abre}>
      <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#message-square-plus`} /></svg>
    </button>
  )
}

function Tabla({ t, nombre, cm }) {
  return (
    <>
      <Resumen r={t} uno="fila" varios="filas" />
      {t.cols.length > 0 && (
        <div class="cel-marco" tabindex={0} role="region" aria-label={`Filas de ${nombre}`}>
          <table class="cel-tabla">
            <thead>
              <tr>
                <th scope="col"><span class="sr">Cambio</span></th>
                <th scope="col" class="cel-n">Antes</th>
                <th scope="col" class="cel-n">Ahora</th>
                {t.cols.map((c, i) => (
                  <th key={i} scope="col" data-op={c.op}>
                    {c.old !== undefined && c.op === 'ren' && <del>{c.old}</del>}{' '}{c.name || <i>sin nombre</i>}
                    {COLUMNA[c.op] && <small> (columna {COLUMNA[c.op]}{c.from ? `, antes era la ${c.from}` : ''})</small>}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {t.rows.map((r, i) =>
                r.op === 'gap' ? (
                  <tr key={i} class="cel-hueco"><td colSpan={t.cols.length + 3}>{cuenta(r.n, 'fila sin cambios', 'filas sin cambios')}</td></tr>
                ) : (
                  <Fragment key={i}>
                  <tr data-op={r.op}>
                    <th scope="row" class="cel-signo">
                      <span aria-hidden="true">{SIGNO[r.op] || ''}</span><span class="sr">{FILA[r.op] || 'Sin cambios'}</span>
                      {cm.puede && <Comentar nombre={`fila ${r.b || r.a}`} iconos={cm.iconos} abre={() => cm.abre(sitio(r.a, r.b))} />}
                    </th>
                    <td class="cel-n">{r.a || ''}</td>
                    <td class="cel-n">{r.b || ''}</td>
                    {(r.c || []).map((c, j) => (
                      <td key={j} data-op={c.c ? 'mod' : t.cols[j]?.op === 'add' || t.cols[j]?.op === 'del' ? t.cols[j].op : undefined}>
                        {c.c ? (
                          <>
                            <del><span class="sr">antes: </span>{c.o || ''}</del>
                            <ins><span class="sr">ahora: </span>{c.t}</ins>
                          </>
                        ) : c.t}
                      </td>
                    ))}
                  </tr>
                  {cm.hay(sitio(r.a, r.b)) && (
                    <tr><td class="cel-hilos-fila" colSpan={t.cols.length + 3}>{cm.pinta(sitio(r.a, r.b), `fila ${r.b || r.a}`)}</td></tr>
                  )}
                  </Fragment>
                ),
              )}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}

function Lineas({ lineas }) {
  if (!lineas?.length) return null
  return (
    <pre class="cel-codigo">
      {lineas.map((l, i) =>
        l.op === 'gap' || l.op === 'more' ? (
          <span key={i} class="cel-linea cel-hueco">{cuenta(l.n, 'línea', 'líneas')} {l.op === 'gap' ? 'sin cambios' : 'más que no se muestran aquí'}</span>
        ) : (
          <span key={i} class="cel-linea" data-op={l.op}>
            <span aria-hidden="true">{SIGNO[l.op] || ' '} </span>
            {l.op && <span class="sr">{l.op === 'add' ? 'Añadida: ' : 'Quitada: '}</span>}
            {l.t || ''}
          </span>
        ),
      )}
    </pre>
  )
}

function Salidas({ rotulo, lista }) {
  return (
    <div class="cel-lado">
      <h4>{rotulo}</h4>
      {!lista?.length && <p class="cel-nota">Sin salida.</p>}
      {(lista || []).map((s, i) =>
        s.kind === 'imagen' && s.src?.startsWith('data:image/') ? (
          <img key={i} src={s.src} alt={`${rotulo}: imagen ${i + 1}`} loading="lazy" decoding="async" />
        ) : s.kind === 'nota' ? (
          <p key={i} class="cel-nota">{s.text}</p>
        ) : (
          <pre key={i} class="cel-codigo" data-clase={s.kind}>{s.text}</pre>
        ),
      )}
    </div>
  )
}

// El markdown de una celda de texto, ya pintado y limpiado por el servidor.
function Pintado({ rotulo, html }) {
  // Un mapa o una pieza llega como dibujo: su rótulo no habla de texto.
  const que = html.startsWith('<figure') ? rotulo.replace('Texto', 'Dibujo') : rotulo
  return (
    <div class="cel-lado">
      <h4>{que}</h4>
      <div class="prosa" hx-disable="" dangerouslySetInnerHTML={{ __html: html }} />
    </div>
  )
}

// Con `doc` son los bloques de un markdown: se enseñan pintados (las líneas, solo si no se pintó) y se comentan en «Líneas».
function Cuaderno({ nb, cm, doc }) {
  const uno = doc ? 'bloque' : 'celda'
  return (
    <>
      <Resumen r={nb} uno={uno} varios={uno + 's'} />
      <ol class="cel-celdas">
        {nb.cells.map((c, i) =>
          c.op === 'gap' ? (
            <li key={i} class="cel-hueco">{cuenta(c.n, uno + ' sin cambios', uno + 's sin cambios')}</li>
          ) : (
            <li key={i} class="cel-celda" data-op={c.op}>
              <h3>
                <span aria-hidden="true">{SIGNO[c.op]} </span>{doc ? 'Bloque' : 'Celda'} {c.b || c.a} · {doc ? BLOQUE[c.op] : `${tipoDe(c.type)} · ${CELDA[c.op]}`}
                {c.a > 0 && c.b > 0 && c.a !== c.b && <small> (antes era {doc ? 'el' : 'la'} {c.a})</small>}
                {!c.b && <small> (posición de antes)</small>}
                {cm.puede && !doc && <Comentar nombre={`celda ${c.b || c.a}`} iconos={cm.iconos} abre={() => cm.abre(sitio(c.a, c.b))} />}
              </h3>
              {!(doc && (c.md_before || c.md_after)) && <Lineas lineas={c.lines} />}
              {(c.md_before || c.md_after) && (
                <div class="cel-salidas">
                  {c.md_before && <Pintado rotulo={c.b ? 'Texto antes' : 'Texto quitado'} html={c.md_before} />}
                  {c.md_after && <Pintado rotulo={c.a ? 'Texto ahora' : 'Texto nuevo'} html={c.md_after} />}
                </div>
              )}
              {c.outputs && (
                <div class="cel-salidas">
                  {c.a > 0 && <Salidas rotulo="Salida antes" lista={c.before} />}
                  {c.b > 0 && <Salidas rotulo="Salida ahora" lista={c.after} />}
                </div>
              )}
              {cm.hay(sitio(c.a, c.b)) && cm.pinta(sitio(c.a, c.b), `celda ${c.b || c.a}`)}
            </li>
          ),
        )}
      </ol>
    </>
  )
}

export function Celdas({ url, nombre, pide, textoError, verLineas, Estado, iconos, com, base, tx }) {
  const [st, setSt] = useState({ fase: 'cargando' })
  const [abierta, setAbierta] = useState(null) // la celda o fila en la que se escribe un hilo nuevo
  const [intento, setIntento] = useState(0)
  useEffect(() => {
    const ac = new AbortController()
    setSt({ fase: 'cargando' })
    pide(url, ac.signal).then(
      (d) => setSt(d && d.kind ? { fase: 'listo', d } : { fase: 'error', st: -1 }),
      (e) => { if (!(e && e.name === 'AbortError')) setSt({ fase: 'error', st: e && e.status != null ? e.status : 0 }) },
    )
    return () => ac.abort()
  }, [url, intento])
  const documento = /\.(md|markdown|mdown|mdwn|mkd|mkdn|mkdown|mdx|rmd|qmd|rst|adoc|asciidoc|org|geojson|topojson|stl|mmd|mermaid)$|(^|[/.])(openapi|swagger)\.(json|ya?ml)$/i.test(nombre)
  const comparar = documento ? 'preparar la vista de los cambios' : 'comparar por celdas'
  const aLineas = verLineas && <button type="button" class="btn" onClick={verLineas}>Ver las líneas</button>
  if (st.fase === 'error')
    return (
      <Estado error icono="triangle-alert" titulo={`No se pudo ${comparar}`} texto={textoError(st.st)} iconos={iconos}
        accion={<><button type="button" class="btn" onClick={() => setIntento((n) => n + 1)}>Reintentar</button> {aLineas}</>} />
    )
  if (st.fase === 'cargando')
    return (
      <div class="diff-cargando" role="status" aria-busy="true">
        <span class="sr">{documento ? 'Preparando la vista de los cambios' : 'Comparando por celdas'}</span>
        {Array.from({ length: 10 }, (_, i) => <i key={i} />)}
      </div>
    )
  const d = st.d
  // Los hilos sobre celdas de este archivo; los de otra versión ya salen arriba, con lo que comentaban.
  const hilos = com.hilos.filter((h) => h.cell && !h.outdated && h.path === nombre)
  if (d.why)
    return (
      <>
        <Viejos deCeldas hilos={hilos} com={com} base={base} tx={tx} />
        <Estado icono="info" titulo={documento ? 'Sin vista de los cambios' : 'Sin comparación por celdas'} texto={d.why} iconos={iconos} accion={aLineas} />
      </>
    )
  const sitios = d.table
    ? d.table.rows.filter((r) => r.op !== 'gap').map((r) => sitio(r.a, r.b))
    : (d.notebook?.cells || []).filter((c) => c.op !== 'gap').map((c) => sitio(c.a, c.b))
  const { en, sueltos } = reparte(hilos, sitios)
  const cm = {
    puede: com.puede,
    iconos,
    abre: (s) => setAbierta(clave(s)),
    hay: (s) => abierta === clave(s) || en.get(clave(s))?.length > 0,
    pinta: (s, que) => (
      <DeCelda key={clave(s)} hilos={en.get(clave(s)) || []} nuevo={abierta === clave(s)} cierraNuevo={() => setAbierta(null)}
        com={com} base={base} tx={tx} path={nombre} side={s.side} cell={s.cell} nombre={que} />
    ),
  }
  return (
    <div class="cel">
      {(d.notes || []).map((n) => <p key={n} class="cel-nota" role="status">{n}</p>)}
      <Viejos deCeldas hilos={sueltos} com={com} base={base} tx={tx} />
      {d.table && <Tabla t={d.table} nombre={nombre} cm={cm} />}
      {d.notebook && <Cuaderno nb={d.notebook} cm={cm} doc={d.kind === 'documento'} />}
    </div>
  )
}
