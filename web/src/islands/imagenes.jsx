// Antes y después de una imagen (docs/diseno/COMPARAR-IMAGENES.md). Pide diff.json?imagen=1, que dice cómo es cada versión; las
// imágenes las carga el navegador desde /crudo, siempre dentro de <img> (un SVG así no ejecuta nada).
import { useState, useEffect } from 'preact/hooks'

const MODOS = [['lado', 'Al lado'], ['superpuesta', 'Superpuestas'], ['cortina', 'Cortina']]
let modoElegido = 'lado' // se conserva al pasar de una imagen a otra

const medidas = (m) => `${m[0].toLocaleString('es')} × ${m[1].toLocaleString('es')} px`

function Par({ d, nombre }) {
  const [modo, setModo] = useState(modoElegido)
  const [pos, setPos] = useState(50)
  const [medido, setMedido] = useState({}) // lado -> [ancho, alto] con que lo pinta el navegador
  const [fallo, setFallo] = useState({})
  const [vez, setVez] = useState({}) // cada reintento es un <img> nuevo
  const lados = [['antes', 'Antes', d.before], ['despues', 'Después', d.after]].filter((l) => l[2])
  // Manda lo que pinta el navegador (una foto girada por su EXIF), salvo en un SVG: ahí valen las del archivo, y sin ellas el
  // tamaño que el navegador le inventa sirve para colocarlo pero no se dice.
  const svg = /\.svg$/i.test(nombre)
  const delArchivo = (s) => (s.width && s.height ? [s.width, s.height] : null)
  const medida = (k, s) => (svg && delArchivo(s)) || medido[k] || delArchivo(s)
  // Las dos a la misma escala, la de la mayor: así se nota un recorte o un cambio de tamaño.
  const W = Math.max(0, ...lados.map(([k, , s]) => medida(k, s)?.[0] || 0)) || 480
  const H = Math.max(0, ...lados.map(([k, , s]) => medida(k, s)?.[1] || 0)) || 320
  const seVe = (k, s) => !!s?.src && !fallo[k]
  const dos = seVe('antes', d.before) && seVe('despues', d.after)
  const ver = dos ? modo : 'lado'
  const elige = (m) => { modoElegido = m; setModo(m) }

  return (
    <div class="cimg">
      {!d.before && <p class="cimg-dicho">Imagen nueva: no había una versión anterior.</p>}
      {!d.after && <p class="cimg-dicho">Imagen eliminada: no hay una versión nueva.</p>}
      {d.same && <p class="cimg-dicho">Las dos versiones tienen exactamente el mismo contenido.</p>}
      {dos && (
        <div class="cimg-mandos">
          <div class="conmutador" role="group" aria-label="Cómo comparar">
            {MODOS.map(([m, t]) => <button key={m} type="button" aria-pressed={ver === m} onClick={() => elige(m)}>{t}</button>)}
          </div>
          {ver !== 'lado' && (
            <label class="cimg-control">
              <span aria-hidden="true">Antes</span>
              <input type="range" min="0" max="100" value={pos} onInput={(e) => setPos(+e.currentTarget.value)}
                aria-label={ver === 'cortina' ? 'Posición de la cortina' : 'Opacidad de la versión nueva'}
                aria-valuetext={ver === 'cortina' ? `${pos} %: antes a la izquierda de la línea, después a la derecha` : `Versión nueva al ${pos} %`} />
              <span aria-hidden="true">Después</span>
            </label>
          )}
        </div>
      )}
      <div class="cimg-lienzo" data-modo={ver} data-lados={lados.length}
        style={{ '--cimg-ancho': W + 'px', '--cimg-razon': String(W / H), '--cimg-pos': pos + '%' }}>
        {lados.map(([k, rotulo, s]) => {
          const m = medida(k, s)
          return (
            <figure key={k} class={'cimg-lado cimg-' + k}>
              <figcaption>
                <b>{rotulo}</b>
                <span>{m && (!svg || delArchivo(s)) && `${medidas(m)} · `}{s.size}{k === 'despues' && d.delta && ` (${d.delta})`}</span>
              </figcaption>
              <div class={'cimg-capa' + (seVe(k, s) ? '' : ' cimg-nota')} style={ver === 'superpuesta' && k === 'despues' ? { opacity: pos / 100 } : undefined}>
                {seVe(k, s) ? (
                  <img key={vez[k] || 0} src={s.src} alt={`${rotulo}: ${nombre}`} decoding="async" style={{ width: m ? (m[0] / W) * 100 + '%' : '100%' }}
                    onLoad={(e) => {
                      const { naturalWidth: w, naturalHeight: h } = e.currentTarget
                      if (w && h) setMedido((p) => ({ ...p, [k]: [w, h] }))
                    }}
                    onError={() => setFallo((p) => ({ ...p, [k]: true }))} />
                ) : (
                  <div>
                    <p role="status">{fallo[k] ? 'No se pudo cargar la imagen. Puede que el servidor esté ocupado.' : s.note}</p>
                    {fallo[k] && <button type="button" class="btn btn-pequeno" onClick={() => { setVez((p) => ({ ...p, [k]: (p[k] || 0) + 1 })); setFallo((p) => ({ ...p, [k]: false })) }}>Reintentar</button>}
                    {s.download && <a href={s.download} download>Descargar</a>}
                  </div>
                )}
              </div>
            </figure>
          )
        })}
        {ver === 'cortina' && <div class="cimg-linea" aria-hidden="true" />}
      </div>
    </div>
  )
}

export function Imagenes({ url, nombre, pide, textoError, Estado, iconos }) {
  const [st, setSt] = useState({ fase: 'cargando' })
  const [intento, setIntento] = useState(0)
  useEffect(() => {
    const ac = new AbortController()
    setSt({ fase: 'cargando' })
    pide(url, ac.signal).then(
      (d) => setSt(d && (d.before || d.after || d.why) ? { fase: 'listo', d } : { fase: 'error', st: -1 }),
      (e) => { if (!(e && e.name === 'AbortError')) setSt({ fase: 'error', st: e && e.status != null ? e.status : 0 }) },
    )
    return () => ac.abort()
  }, [url, intento])
  if (st.fase === 'error')
    return (
      <Estado error icono="triangle-alert" titulo="No se pudo comparar la imagen" texto={textoError(st.st)} iconos={iconos}
        accion={<button type="button" class="btn" onClick={() => setIntento((n) => n + 1)}>Reintentar</button>} />
    )
  if (st.fase === 'cargando')
    return (
      <div class="diff-cargando" role="status" aria-busy="true">
        <span class="sr">Cargando la imagen</span>
        {Array.from({ length: 8 }, (_, i) => <i key={i} />)}
      </div>
    )
  if (st.d.why) return <Estado icono="info" titulo="Sin comparación de la imagen" texto={st.d.why} iconos={iconos} />
  return <Par d={st.d} nombre={nombre} />
}
