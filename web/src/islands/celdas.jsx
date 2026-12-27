// Cambios por celdas (docs/diseno/CAMBIOS-POR-CELDAS.md): un CSV, un TSV o un cuaderno se comparan por filas, celdas y salidas.
// Pide diff.json?celdas=1. Todo lo que llega es texto, que Preact escapa, o una imagen data: que el servidor ya comprobó.
import { Fragment } from 'preact'
import { useState, useEffect } from 'preact/hooks'
import { DeCelda, Viejos } from './comentarios.jsx'
import { tx, txn } from '../js/idioma.js'

const SIGNO = { add: '+', del: '−', mod: '±', mov: '↕' }
const FILA = { add: tx('Row added', 'Fila añadida'), del: tx('Row removed', 'Fila quitada'), mod: tx('Row changed', 'Fila cambiada'), mov: tx('Row moved', 'Fila movida') }
const COLUMNA = { add: tx('new column', 'columna nueva'), del: tx('removed column', 'columna quitada'), mov: tx('moved', 'columna movida') }
const CELDA = { add: tx('added', 'añadida'), del: tx('removed', 'quitada'), mod: tx('changed', 'cambiada') }
const BLOQUE = { add: tx('added', 'añadido'), del: tx('removed', 'quitado'), mod: tx('changed', 'cambiado') }
const TIPO = { code: tx('code', 'código'), markdown: tx('text', 'texto'), raw: tx('raw', 'cruda') }
// El tipo lo escribe el cuaderno: «constructor» no es un tipo de celda.
const tipoDe = (t) => (Object.hasOwn(TIPO, t) ? TIPO[t] : t)

// Las cuentas de cada cosa que se compara: filas, celdas o bloques.
const CUENTAS = {
  fila: {
    added: (n) => txn(n, ['%s row added', '%s rows added'], ['%s fila añadida', '%s filas añadidas']),
    removed: (n) => txn(n, ['%s row removed', '%s rows removed'], ['%s fila quitada', '%s filas quitadas']),
    changed: (n) => txn(n, ['%s row changed', '%s rows changed'], ['%s fila cambiada', '%s filas cambiadas']),
    moved: (n) => txn(n, ['%s row moved', '%s rows moved'], ['%s fila movida', '%s filas movidas']),
    igual: (n) => txn(n, ['%s unchanged row', '%s unchanged rows'], ['%s fila sin cambios', '%s filas sin cambios']),
    nada: tx('No row changed.', 'Ninguna fila cambiada.'),
  },
  celda: {
    added: (n) => txn(n, ['%s cell added', '%s cells added'], ['%s celda añadida', '%s celdas añadidas']),
    removed: (n) => txn(n, ['%s cell removed', '%s cells removed'], ['%s celda quitada', '%s celdas quitadas']),
    changed: (n) => txn(n, ['%s cell changed', '%s cells changed'], ['%s celda cambiada', '%s celdas cambiadas']),
    moved: (n) => txn(n, ['%s cell moved', '%s cells moved'], ['%s celda movida', '%s celdas movidas']),
    igual: (n) => txn(n, ['%s unchanged cell', '%s unchanged cells'], ['%s celda sin cambios', '%s celdas sin cambios']),
    nada: tx('No cell changed.', 'Ninguna celda cambiada.'),
  },
  bloque: {
    added: (n) => txn(n, ['%s block added', '%s blocks added'], ['%s bloque añadido', '%s bloques añadidos']),
    removed: (n) => txn(n, ['%s block removed', '%s blocks removed'], ['%s bloque quitado', '%s bloques quitados']),
    changed: (n) => txn(n, ['%s block changed', '%s blocks changed'], ['%s bloque cambiado', '%s bloques cambiados']),
    moved: (n) => txn(n, ['%s block moved', '%s blocks moved'], ['%s bloque movido', '%s bloques movidos']),
    igual: (n) => txn(n, ['%s unchanged block', '%s unchanged blocks'], ['%s bloque sin cambios', '%s bloques sin cambios']),
    nada: tx('No block changed.', 'Ningún bloque cambiado.'),
  },
}

function Resumen({ r, tipo }) {
  const c = CUENTAS[tipo]
  const p = ['added', 'removed', 'changed', 'moved'].filter((k) => r[k]).map((k) => c[k](r[k]))
  return <p class="cel-resumen">{p.length ? p.join(' · ') : c.nada}</p>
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
    <button type="button" class="boton-icono cel-comentar" aria-label={tx(`Comment on ${nombre}`, `Comentar la ${nombre}`)} title={tx(`Comment on ${nombre}`, `Comentar la ${nombre}`)} onClick={abre}>
      <svg class="i" aria-hidden="true" focusable="false"><use href={`${iconos}#message-square-plus`} /></svg>
    </button>
  )
}

function Tabla({ t, nombre, cm }) {
  const fila = (r) => tx(`row ${r.b || r.a}`, `fila ${r.b || r.a}`)
  return (
    <>
      <Resumen r={t} tipo="fila" />
      {t.cols.length > 0 && (
        <div class="cel-marco" tabindex={0} role="region" aria-label={tx(`Rows of ${nombre}`, `Filas de ${nombre}`)}>
          <table class="cel-tabla">
            <thead>
              <tr>
                <th scope="col"><span class="sr">{tx('Change', 'Cambio')}</span></th>
                <th scope="col" class="cel-n">{tx('Before', 'Antes')}</th>
                <th scope="col" class="cel-n">{tx('Now', 'Ahora')}</th>
                {t.cols.map((c, i) => (
                  <th key={i} scope="col" data-op={c.op}>
                    {c.old !== undefined && c.op === 'ren' && <del>{c.old}</del>}{' '}{c.name || <i>{tx('unnamed', 'sin nombre')}</i>}
                    {COLUMNA[c.op] && <small> ({COLUMNA[c.op]}{c.from ? tx(`, was column ${c.from}`, `, antes era la ${c.from}`) : ''})</small>}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {t.rows.map((r, i) =>
                r.op === 'gap' ? (
                  <tr key={i} class="cel-hueco"><td colSpan={t.cols.length + 3}>{CUENTAS.fila.igual(r.n)}</td></tr>
                ) : (
                  <Fragment key={i}>
                  <tr data-op={r.op}>
                    <th scope="row" class="cel-signo">
                      <span aria-hidden="true">{SIGNO[r.op] || ''}</span><span class="sr">{FILA[r.op] || tx('Unchanged', 'Sin cambios')}</span>
                      {cm.puede && <Comentar nombre={fila(r)} iconos={cm.iconos} abre={() => cm.abre(sitio(r.a, r.b))} />}
                    </th>
                    <td class="cel-n">{r.a || ''}</td>
                    <td class="cel-n">{r.b || ''}</td>
                    {(r.c || []).map((c, j) => (
                      <td key={j} data-op={c.c ? 'mod' : t.cols[j]?.op === 'add' || t.cols[j]?.op === 'del' ? t.cols[j].op : undefined}>
                        {c.c ? (
                          <>
                            <del><span class="sr">{tx('before: ', 'antes: ')}</span>{c.o || ''}</del>
                            <ins><span class="sr">{tx('now: ', 'ahora: ')}</span>{c.t}</ins>
                          </>
                        ) : c.t}
                      </td>
                    ))}
                  </tr>
                  {cm.hay(sitio(r.a, r.b)) && (
                    <tr><td class="cel-hilos-fila" colSpan={t.cols.length + 3}>{cm.pinta(sitio(r.a, r.b), fila(r))}</td></tr>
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
          <span key={i} class="cel-linea cel-hueco">
            {l.op === 'gap'
              ? txn(l.n, ['%s unchanged line', '%s unchanged lines'], ['%s línea sin cambios', '%s líneas sin cambios'])
              : txn(l.n, ['%s more line not shown here', '%s more lines not shown here'], ['%s línea más que no se muestra aquí', '%s líneas más que no se muestran aquí'])}
          </span>
        ) : (
          <span key={i} class="cel-linea" data-op={l.op}>
            <span aria-hidden="true">{SIGNO[l.op] || ' '} </span>
            {l.op && <span class="sr">{l.op === 'add' ? tx('Added: ', 'Añadida: ') : tx('Removed: ', 'Quitada: ')}</span>}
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
      {!lista?.length && <p class="cel-nota">{tx('No output.', 'Sin salida.')}</p>}
      {(lista || []).map((s, i) =>
        s.kind === 'imagen' && s.src?.startsWith('data:image/') ? (
          <img key={i} src={s.src} alt={tx(`${rotulo}: image ${i + 1}`, `${rotulo}: imagen ${i + 1}`)} loading="lazy" decoding="async" />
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
function Pintado({ rotulo, dibujo, html }) {
  // Un mapa o una pieza llega como dibujo: su rótulo no habla de texto.
  const que = html.startsWith('<figure') ? dibujo : rotulo
  return (
    <div class="cel-lado">
      <h4>{que}</h4>
      <div class="prosa" hx-disable="" dangerouslySetInnerHTML={{ __html: html }} />
    </div>
  )
}

// Con `doc` son los bloques de un markdown: se enseñan pintados (las líneas, solo si no se pintó) y se comentan en «Líneas».
function Cuaderno({ nb, cm, doc }) {
  const tipo = doc ? 'bloque' : 'celda'
  const celda = (c) => tx(`cell ${c.b || c.a}`, `celda ${c.b || c.a}`)
  return (
    <>
      <Resumen r={nb} tipo={tipo} />
      <ol class="cel-celdas">
        {nb.cells.map((c, i) =>
          c.op === 'gap' ? (
            <li key={i} class="cel-hueco">{CUENTAS[tipo].igual(c.n)}</li>
          ) : (
            <li key={i} class="cel-celda" data-op={c.op}>
              <h3>
                <span aria-hidden="true">{SIGNO[c.op]} </span>{doc ? tx('Block', 'Bloque') : tx('Cell', 'Celda')} {c.b || c.a} · {doc ? BLOQUE[c.op] : `${tipoDe(c.type)} · ${CELDA[c.op]}`}
                {c.a > 0 && c.b > 0 && c.a !== c.b && <small> {doc ? tx(`(was ${c.a})`, `(antes era el ${c.a})`) : tx(`(was ${c.a})`, `(antes era la ${c.a})`)}</small>}
                {!c.b && <small> {tx('(old position)', '(posición de antes)')}</small>}
                {cm.puede && !doc && <Comentar nombre={celda(c)} iconos={cm.iconos} abre={() => cm.abre(sitio(c.a, c.b))} />}
              </h3>
              {!(doc && (c.md_before || c.md_after)) && <Lineas lineas={c.lines} />}
              {(c.md_before || c.md_after) && (
                <div class="cel-salidas">
                  {c.md_before && (
                    <Pintado html={c.md_before} rotulo={c.b ? tx('Text before', 'Texto antes') : tx('Removed text', 'Texto quitado')}
                      dibujo={c.b ? tx('Drawing before', 'Dibujo antes') : tx('Removed drawing', 'Dibujo quitado')} />
                  )}
                  {c.md_after && (
                    <Pintado html={c.md_after} rotulo={c.a ? tx('Text now', 'Texto ahora') : tx('New text', 'Texto nuevo')}
                      dibujo={c.a ? tx('Drawing now', 'Dibujo ahora') : tx('New drawing', 'Dibujo nuevo')} />
                  )}
                </div>
              )}
              {c.outputs && (
                <div class="cel-salidas">
                  {c.a > 0 && <Salidas rotulo={tx('Output before', 'Salida antes')} lista={c.before} />}
                  {c.b > 0 && <Salidas rotulo={tx('Output now', 'Salida ahora')} lista={c.after} />}
                </div>
              )}
              {cm.hay(sitio(c.a, c.b)) && cm.pinta(sitio(c.a, c.b), celda(c))}
            </li>
          ),
        )}
      </ol>
    </>
  )
}

// El @N llega en `tx`; aquí se llama `cambio` para no tapar el tx de los textos.
export function Celdas({ url, nombre, pide, textoError, verLineas, Estado, iconos, com, base, tx: cambio }) {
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
  const aLineas = verLineas && <button type="button" class="btn" onClick={verLineas}>{tx('View lines', 'Ver las líneas')}</button>
  if (st.fase === 'error')
    return (
      <Estado error icono="triangle-alert" texto={textoError(st.st)} iconos={iconos}
        titulo={documento ? tx("Couldn't prepare the view of changes", 'No se pudo preparar la vista de los cambios') : tx("Couldn't compare by cell", 'No se pudo comparar por celdas')}
        accion={<><button type="button" class="btn" onClick={() => setIntento((n) => n + 1)}>{tx('Retry', 'Reintentar')}</button> {aLineas}</>} />
    )
  if (st.fase === 'cargando')
    return (
      <div class="diff-cargando" role="status" aria-busy="true">
        <span class="sr">{documento ? tx('Preparing the view of changes', 'Preparando la vista de los cambios') : tx('Comparing by cell', 'Comparando por celdas')}</span>
        {Array.from({ length: 10 }, (_, i) => <i key={i} />)}
      </div>
    )
  const d = st.d
  // Los hilos sobre celdas de este archivo; los de otra versión ya salen arriba, con lo que comentaban.
  const hilos = com.hilos.filter((h) => h.cell && !h.outdated && h.path === nombre)
  if (d.why)
    return (
      <>
        <Viejos deCeldas hilos={hilos} com={com} base={base} tx={cambio} />
        <Estado icono="info" titulo={documento ? tx('No view of the changes', 'Sin vista de los cambios') : tx('No cell comparison', 'Sin comparación por celdas')} texto={d.why} iconos={iconos} accion={aLineas} />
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
        com={com} base={base} tx={cambio} path={nombre} side={s.side} cell={s.cell} nombre={que} />
    ),
  }
  return (
    <div class="cel">
      {(d.notes || []).map((n) => <p key={n} class="cel-nota" role="status">{n}</p>)}
      <Viejos deCeldas hilos={sueltos} com={com} base={base} tx={cambio} />
      {d.table && <Tabla t={d.table} nombre={nombre} cm={cm} />}
      {d.notebook && <Cuaderno nb={d.notebook} cm={cm} doc={d.kind === 'documento'} />}
    </div>
  )
}
