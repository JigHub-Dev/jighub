// Cambios por celdas (docs/diseno/CAMBIOS-POR-CELDAS.md): un CSV, un TSV o un cuaderno se comparan por filas, celdas y salidas.
// Pide diff.json?celdas=1. Todo lo que llega es texto, que Preact escapa, o una imagen data: que el servidor ya comprobó.
import { useState, useEffect } from 'preact/hooks'

const num = (n) => n.toLocaleString('es')
const cuenta = (n, uno, varios) => (n === 1 ? `1 ${uno}` : `${num(n)} ${varios}`)
const SIGNO = { add: '+', del: '−', mod: '±' }
const FILA = { add: 'Fila añadida', del: 'Fila quitada', mod: 'Fila cambiada' }
const COLUMNA = { add: 'nueva', del: 'quitada' }
const CELDA = { add: 'añadida', del: 'quitada', mod: 'cambiada' }
const TIPO = { code: 'código', markdown: 'texto', raw: 'cruda' }

function Resumen({ r, uno, varios }) {
  const p = []
  if (r.added) p.push(cuenta(r.added, `${uno} añadida`, `${varios} añadidas`))
  if (r.removed) p.push(cuenta(r.removed, `${uno} quitada`, `${varios} quitadas`))
  if (r.changed) p.push(cuenta(r.changed, `${uno} cambiada`, `${varios} cambiadas`))
  return <p class="cel-resumen">{p.length ? p.join(' · ') : `Ninguna ${uno} cambiada.`}</p>
}

function Tabla({ t, nombre }) {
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
                    {COLUMNA[c.op] && <small> (columna {COLUMNA[c.op]})</small>}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {t.rows.map((r, i) =>
                r.op === 'gap' ? (
                  <tr key={i} class="cel-hueco"><td colSpan={t.cols.length + 3}>{cuenta(r.n, 'fila sin cambios', 'filas sin cambios')}</td></tr>
                ) : (
                  <tr key={i} data-op={r.op}>
                    <th scope="row" class="cel-signo"><span aria-hidden="true">{SIGNO[r.op] || ''}</span><span class="sr">{FILA[r.op] || 'Sin cambios'}</span></th>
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

function Cuaderno({ nb }) {
  return (
    <>
      <Resumen r={nb} uno="celda" varios="celdas" />
      <ol class="cel-celdas">
        {nb.cells.map((c, i) =>
          c.op === 'gap' ? (
            <li key={i} class="cel-hueco">{cuenta(c.n, 'celda sin cambios', 'celdas sin cambios')}</li>
          ) : (
            <li key={i} class="cel-celda" data-op={c.op}>
              <h3>
                <span aria-hidden="true">{SIGNO[c.op]} </span>Celda {c.b || c.a} · {TIPO[c.type] || c.type} · {CELDA[c.op]}
                {c.a > 0 && c.b > 0 && c.a !== c.b && <small> (antes era la {c.a})</small>}
                {!c.b && <small> (posición de antes)</small>}
              </h3>
              <Lineas lineas={c.lines} />
              {c.outputs && (
                <div class="cel-salidas">
                  {c.a > 0 && <Salidas rotulo="Salida antes" lista={c.before} />}
                  {c.b > 0 && <Salidas rotulo="Salida ahora" lista={c.after} />}
                </div>
              )}
            </li>
          ),
        )}
      </ol>
    </>
  )
}

export function Celdas({ url, nombre, pide, textoError, verLineas, Estado, iconos }) {
  const [st, setSt] = useState({ fase: 'cargando' })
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
  const aLineas = verLineas && <button type="button" class="btn" onClick={verLineas}>Ver las líneas</button>
  if (st.fase === 'error')
    return (
      <Estado error icono="triangle-alert" titulo="No se pudo comparar por celdas" texto={textoError(st.st)} iconos={iconos}
        accion={<><button type="button" class="btn" onClick={() => setIntento((n) => n + 1)}>Reintentar</button> {aLineas}</>} />
    )
  if (st.fase === 'cargando')
    return (
      <div class="diff-cargando" role="status" aria-busy="true">
        <span class="sr">Comparando por celdas</span>
        {Array.from({ length: 10 }, (_, i) => <i key={i} />)}
      </div>
    )
  const d = st.d
  if (d.why) return <Estado icono="info" titulo="Sin comparación por celdas" texto={d.why} iconos={iconos} accion={aLineas} />
  return (
    <div class="cel">
      {(d.notes || []).map((n) => <p key={n} class="cel-nota" role="status">{n}</p>)}
      {d.table && <Tabla t={d.table} nombre={nombre} />}
      {d.notebook && <Cuaderno nb={d.notebook} />}
    </div>
  )
}
