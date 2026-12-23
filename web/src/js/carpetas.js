// La lista de archivos del diff como árbol de carpetas. Sin DOM.

export const carpetaDe = (ruta) => ruta.slice(0, ruta.lastIndexOf('/') + 1)

// El árbol de las posiciones de `vis`. Cada carpeta y cada archivo queda donde apareció por primera vez, así «Primero lo
// delicado» sigue mandando. Las claves de `hijos` son la ruta de una carpeta o la posición de un archivo.
function arbol(vis, files) {
  const raiz = { dir: '', hijos: new Map(), n: 0 }
  for (const fi of vis) {
    const partes = files[fi].path.split('/')
    let nodo = raiz
    for (let k = 1; k < partes.length; k++) {
      const dir = partes.slice(0, k).join('/') + '/'
      let sig = nodo.hijos.get(dir)
      if (!sig) nodo.hijos.set(dir, (sig = { dir, hijos: new Map(), n: 0 }))
      sig.n++
      nodo = sig
    }
    nodo.hijos.set(fi, { fi })
  }
  return raiz
}

// filasDeArbol son las filas que se ven: {dir, nom, n, abierta, nivel, padre} por carpeta y {fi, nivel, padre} por archivo;
// padre es la posición de la fila de su carpeta (-1 en la raíz). Una carpeta que solo tiene otra va junta con ella («a/b/»).
export function filasDeArbol(vis, files, plegadas = new Set()) {
  const out = []
  const baja = (nodo, nivel, padre) => {
    for (const hijo of nodo.hijos.values()) {
      if (hijo.fi !== undefined) {
        out.push({ fi: hijo.fi, nivel, padre })
        continue
      }
      let c = hijo
      for (;;) {
        const unico = c.hijos.size === 1 ? c.hijos.values().next().value : null
        if (!unico || unico.fi !== undefined) break
        c = unico
      }
      const abierta = !plegadas.has(c.dir)
      const yo = out.push({ dir: c.dir, nom: c.dir.slice(nodo.dir.length), n: c.n, abierta, nivel, padre }) - 1
      if (abierta) baja(c, nivel + 1, yo)
    }
  }
  baja(arbol(vis, files), 0, -1)
  return out
}

// porCarpetas es `vis` en el orden en que el árbol enseña los archivos.
export const porCarpetas = (vis, files) => filasDeArbol(vis, files).flatMap((x) => (x.fi === undefined ? [] : [x.fi]))

// filaDeRuta es la fila de un archivo o, si está dentro de una carpeta plegada, la de esa carpeta; -1 si no está.
export function filaDeRuta(filas, files, ruta) {
  const i = filas.findIndex((x) => x.fi !== undefined && files[x.fi].path === ruta)
  return i >= 0 ? i : filas.findIndex((x) => x.fi === undefined && !x.abierta && ruta.startsWith(x.dir))
}

// teclaArbol dice qué hace una tecla con el cursor en la fila `pos`: {ir: fila}, {alterna: carpeta}, {abre: true} o null.
export function teclaArbol(filas, pos, tecla) {
  if (!filas.length) return null
  const ir = (i) => ({ ir: Math.max(0, Math.min(filas.length - 1, i)) })
  const x = filas[pos]
  const carpeta = x && x.fi === undefined
  switch (tecla) {
    case 'ArrowDown': return ir(pos + 1)
    case 'ArrowUp': return ir(pos < 0 ? 0 : pos - 1)
    case 'Home': return ir(0)
    case 'End': return ir(filas.length - 1)
    case 'PageDown': return ir(pos + 10)
    case 'PageUp': return ir(pos - 10)
    case 'ArrowRight': return !carpeta ? null : x.abierta ? ir(pos + 1) : { alterna: x.dir }
    case 'ArrowLeft': return carpeta && x.abierta ? { alterna: x.dir } : x && x.padre >= 0 ? ir(x.padre) : null
    case 'Enter': return carpeta ? { alterna: x.dir } : { abre: true }
    case ' ': return carpeta ? { alterna: x.dir } : null
    default: return null
  }
}

// revela quita de `plegadas` las carpetas que esconden la ruta; devuelve el mismo conjunto si no la escondía ninguna.
export function revela(plegadas, ruta) {
  const fuera = [...plegadas].filter((dir) => ruta.startsWith(dir))
  if (!fuera.length) return plegadas
  const out = new Set(plegadas)
  for (const dir of fuera) out.delete(dir)
  return out
}

const CLAVE = 'jighub_diff_carpetas'

export function leeCarpetas(almacen = () => localStorage) {
  try {
    return almacen().getItem(CLAVE) === 'si'
  } catch {
    return false
  }
}

export function guardaCarpetas(puesto, almacen = () => localStorage) {
  try {
    almacen().setItem(CLAVE, puesto ? 'si' : 'no')
  } catch {
    // no se recuerda, pero la elección vale mientras la página siga abierta
  }
}

// Las carpetas plegadas se recuerdan por proyecto, las últimas MAX_PLEGADAS.
export const MAX_PLEGADAS = 200
const clavePlegadas = (proyecto) => `jighub_diff_plegadas:${proyecto}`

export function leePlegadas(proyecto, almacen = () => localStorage) {
  try {
    const l = JSON.parse(almacen().getItem(clavePlegadas(proyecto)) || '[]')
    return new Set(Array.isArray(l) ? l.filter((d) => typeof d === 'string') : [])
  } catch {
    return new Set()
  }
}

export function guardaPlegadas(proyecto, plegadas, almacen = () => localStorage) {
  try {
    if (plegadas.size) almacen().setItem(clavePlegadas(proyecto), JSON.stringify([...plegadas].slice(-MAX_PLEGADAS)))
    else almacen().removeItem(clavePlegadas(proyecto))
  } catch {
    // como guardaCarpetas
  }
}
