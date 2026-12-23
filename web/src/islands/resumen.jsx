// Lo que el resumen de revisión dice de un archivo, encima de su diff: sus señales de riesgo y sus definiciones tocadas, cada
// una con un salto a su línea. Debajo, las señales del cambio entero, que filtran la lista.
import { nombreRiesgo, queDef, nombreDef, lineaDef, RIESGOS } from '../js/resumen.js'

export function Resumen({ datos, fallo, archivo, tx, irALinea, filtra }) {
  if (fallo) return <p class="dv-aviso" role="status">{fallo}</p>
  if (!datos) return <p class="dv-aviso" role="status">Resumiendo el cambio…</p>
  const f = datos.porRuta.get(archivo)
  const todos = Object.entries(datos.risks || {})
  return (
    <section class="dv-res" aria-label="Resumen de revisión">
      {datos.version > 0 && datos.version !== +tx && <p>El resumen es de la versión {datos.version}, la actual.</p>}
      {!f ? (
        <p>El resumen no llega a este archivo.</p>
      ) : (
        <>
          {f.risks.length > 0 && (
            <p>
              <b>{f.risks.map(nombreRiesgo).join(' · ')}</b>
              {f.zones && ` (${f.zones.join(', ')})`}
              {f.owners && ` · Responden: ${f.owners.join(' ')}`}
            </p>
          )}
          {f.mixed && <p>El tronco también cambió este archivo entre las dos versiones: puede traer funciones que no son de quien propone.</p>}
          {f.not_analyzed && <p>{f.not_analyzed}</p>}
          {f.definitions.length === 0 && !f.not_analyzed && <p>Sin funciones ni tipos tocados que se reconozcan.</p>}
          {f.definitions.length > 0 && (
            <ul>
              {f.definitions.map((d, i) => (
                <li key={i}>
                  {queDef(d)} <button type="button" title={d.new_sig || d.sig || undefined} onClick={() => irALinea(...lineaDef(d))}><code>{nombreDef(d)}</code></button>
                  {d.moved_to && d.moved_to !== f.path && ` a ${d.moved_to}`}
                </li>
              ))}
              {f.more_definitions > 0 && <li>y {f.more_definitions} más</li>}
            </ul>
          )}
        </>
      )}
      {todos.length > 0 && (
        <p>
          {datos.since > 0 ? 'En lo que cambió desde esa versión:' : 'En todo el cambio:'}{' '}
          {todos.map(([s, n]) => (
            <button key={s} type="button" title="Ver solo esos archivos" onClick={() => filtra('riesgo:' + (RIESGOS[s]?.[0] || s))}>{nombreRiesgo(s)}: {n}</button>
          ))}
        </p>
      )}
    </section>
  )
}
