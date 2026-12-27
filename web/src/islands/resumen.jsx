// Lo que el resumen de revisión dice de un archivo, encima de su diff: sus señales de riesgo y sus definiciones tocadas, cada
// una con un salto a su línea. Debajo, las señales del cambio entero, que filtran la lista.
import { nombreRiesgo, queDef, nombreDef, lineaDef, RIESGOS } from '../js/resumen.js'
import { tx, txn } from '../js/idioma.js'

export function Resumen({ datos, fallo, archivo, tx: cambio, irALinea, filtra }) {
  if (fallo) return <p class="dv-aviso" role="status">{fallo}</p>
  if (!datos) return <p class="dv-aviso" role="status">{tx('Summarizing the change…', 'Resumiendo el cambio…')}</p>
  const f = datos.porRuta.get(archivo)
  const todos = Object.entries(datos.risks || {})
  return (
    <section class="dv-res" aria-label={tx('Review summary', 'Resumen de revisión')}>
      {datos.version > 0 && datos.version !== +cambio && <p>{tx('The summary is for version %s, the current one.', 'El resumen es de la versión %s, la actual.').replace('%s', datos.version)}</p>}
      {!f ? (
        <p>{tx('The summary does not cover this file.', 'El resumen no llega a este archivo.')}</p>
      ) : (
        <>
          {f.risks.length > 0 && (
            <p>
              <b>{f.risks.map(nombreRiesgo).join(' · ')}</b>
              {f.zones && ` (${f.zones.join(', ')})`}
              {f.owners && ` · ${tx('Responsible:', 'Responden:')} ${f.owners.join(' ')}`}
            </p>
          )}
          {f.mixed && <p>{tx('The trunk also changed this file between the two versions: it may include functions that are not the proposer’s.', 'El tronco también cambió este archivo entre las dos versiones: puede traer funciones que no son de quien propone.')}</p>}
          {f.not_analyzed && <p>{f.not_analyzed}</p>}
          {f.definitions.length === 0 && !f.not_analyzed && <p>{tx('No recognized functions or types were touched.', 'Sin funciones ni tipos tocados que se reconozcan.')}</p>}
          {f.definitions.length > 0 && (
            <ul>
              {f.definitions.map((d, i) => (
                <li key={i}>
                  {queDef(d)} <button type="button" title={d.new_sig || d.sig || undefined} onClick={() => irALinea(...lineaDef(d))}><code>{nombreDef(d)}</code></button>
                  {d.moved_to && d.moved_to !== f.path && ` ${tx('to', 'a')} ${d.moved_to}`}
                </li>
              ))}
              {f.more_definitions > 0 && <li>{txn(f.more_definitions, ['and %s more', 'and %s more'], ['y %s más', 'y %s más'])}</li>}
            </ul>
          )}
        </>
      )}
      {todos.length > 0 && (
        <p>
          {datos.since > 0 ? tx('In what changed since that version:', 'En lo que cambió desde esa versión:') : tx('In the whole change:', 'En todo el cambio:')}{' '}
          {todos.map(([s, n]) => (
            <button key={s} type="button" title={tx('Show only those files', 'Ver solo esos archivos')} onClick={() => filtra('riesgo:' + (RIESGOS[s]?.[0] || s))}>{nombreRiesgo(s)}: {n}</button>
          ))}
        </p>
      )}
    </section>
  )
}
