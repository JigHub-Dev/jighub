// La sangría que pide el `.editorconfig` del proyecto, para el editor. El archivo lo escribe cualquiera: los patrones se comparan
// sin expresiones regulares (no hay patrón que cuelgue la pestaña) y todo va con topes.

const TOPE_TEXTO = 32 * 1024
const TOPE_SECCIONES = 100
const TOPE_PATRON = 200
const TOPE_ALTERNATIVAS = 64
const TOPE_CARPETAS = 6

// lee separa un .editorconfig en {raiz, secciones: [{patron, claves}]}.
export function lee(texto) {
  const fuera = { raiz: false, secciones: [] }
  let actual = null
  for (const bruta of texto.slice(0, TOPE_TEXTO).split('\n')) {
    const l = bruta.trim()
    if (!l || l[0] === '#' || l[0] === ';') continue
    if (l[0] === '[' && l.endsWith(']')) {
      if (fuera.secciones.length === TOPE_SECCIONES) break
      actual = { patron: l.slice(1, -1), claves: {} }
      fuera.secciones.push(actual)
      continue
    }
    const igual = l.indexOf('=')
    if (igual < 1) continue
    const clave = l.slice(0, igual).trim().toLowerCase()
    const valor = l.slice(igual + 1).trim().toLowerCase()
    if (actual) actual.claves[clave] = valor
    else if (clave === 'root') fuera.raiz = valor === 'true'
  }
  return fuera
}

// alternativas deshace las llaves: «*.{js,ts}» son dos patrones.
function alternativas(patron) {
  const pendientes = [patron]
  const hechas = []
  while (pendientes.length && hechas.length < TOPE_ALTERNATIVAS) {
    const p = pendientes.shift()
    let abre = -1
    let hondo = 0
    let comas = []
    let partida = false
    for (let i = 0; i < p.length && !partida; i++) {
      if (p[i] === '{') {
        if (!hondo++) [abre, comas] = [i, []]
      } else if (p[i] === ',' && hondo === 1) comas.push(i)
      else if (p[i] === '}' && hondo && !--hondo && comas.length) {
        const cortes = [abre, ...comas, i]
        for (let k = 0; k + 1 < cortes.length && pendientes.length < TOPE_ALTERNATIVAS; k++)
          pendientes.push(p.slice(0, abre) + p.slice(cortes[k] + 1, cortes[k + 1]) + p.slice(i + 1))
        partida = true
      }
    }
    if (!partida) hechas.push(p)
  }
  return hechas
}

// piezas convierte un patrón sin llaves en una lista de {casa(c)} y comodines {varios, cruza}.
function piezas(p) {
  const fuera = []
  for (let i = 0; i < p.length; i++) {
    const c = p[i]
    if (c === '*') {
      const cruza = p[i + 1] === '*'
      while (p[i + 1] === '*') i++
      fuera.push({ varios: true, cruza })
    } else if (c === '?') fuera.push({ casa: (x) => x !== '/' })
    else if (c === '[' && p.indexOf(']', i + 2) > 0) {
      const fin = p.indexOf(']', i + 2)
      const niega = p[i + 1] === '!'
      const letras = p.slice(i + (niega ? 2 : 1), fin)
      fuera.push({ casa: (x) => x !== '/' && letras.includes(x) !== niega })
      i = fin
    } else {
      const lit = c === '\\' && i + 1 < p.length ? p[++i] : c
      fuera.push({ casa: (x) => x === lit })
    }
  }
  return fuera
}

// recorre avanza a la vez por todas las posiciones posibles del texto: cuesta piezas × letras, sin volver atrás.
function recorre(lista, texto) {
  let en = new Uint8Array(texto.length + 1)
  en[0] = 1
  for (const pieza of lista) {
    const sig = new Uint8Array(texto.length + 1)
    for (let i = 0; i <= texto.length; i++) {
      if (pieza.varios) sig[i] = en[i] || (i > 0 && sig[i - 1] && (pieza.cruza || texto[i - 1] !== '/')) ? 1 : 0
      else if (i > 0 && en[i - 1] && pieza.casa(texto[i - 1])) sig[i] = 1
    }
    en = sig
  }
  return en[texto.length] === 1
}

// coincide dice si la sección vale para rel, la ruta desde la carpeta del .editorconfig. Un patrón sin «/» mira solo el nombre.
export function coincide(patron, rel) {
  if (!patron || patron.length > TOPE_PATRON) return false
  const conRuta = patron.includes('/')
  const texto = conRuta ? rel : rel.slice(rel.lastIndexOf('/') + 1)
  return alternativas(conRuta && patron[0] === '/' ? patron.slice(1) : patron).some((p) => recorre(piezas(p), texto))
}

const numero = (v) => (/^[1-8]$/.test(v || '') ? Number(v) : 0)

// sangriaDe junta lo que dicen los .editorconfig para la ruta. archivos = [{dir, texto}] de la raíz hacia dentro: manda lo de
// más adentro y, en un mismo archivo, la sección de más abajo. Devuelve {estilo: 'tab'|'space'|'', ancho: 0..8}.
export function sangriaDe(archivos, ruta) {
  const claves = {}
  for (const { dir, texto } of archivos) {
    const rel = dir ? ruta.slice(dir.length + 1) : ruta
    for (const s of lee(texto).secciones) if (coincide(s.patron, rel)) Object.assign(claves, s.claves)
  }
  const estilo = claves.indent_style === 'tab' || claves.indent_style === 'space' ? claves.indent_style : ''
  const tamano = numero(claves.indent_size)
  const tab = numero(claves.tab_width)
  return { estilo, ancho: estilo === 'tab' || claves.indent_size === 'tab' ? tab || tamano : tamano || tab }
}

// carpetas son las que pueden tener un .editorconfig que valga para la ruta, de la más honda a la raíz.
export function carpetas(ruta) {
  const partes = ruta.split('/').slice(0, -1)
  const fuera = []
  for (let n = Math.min(partes.length, TOPE_CARPETAS); n >= 0; n--) fuera.push(partes.slice(0, n).join('/'))
  return fuera
}

// montaEditorconfig deja en el cuadro (data-ec-estilo, data-ec-ancho y el ancho del tabulador) lo que pide el proyecto, y lo
// vuelve a mirar si cambia la ruta. base es «/organización/proyecto»; alCambiar repinta la barra. Con hay (carpeta → dirección,
// lo que manda la vista de un archivo) no se pide ninguno que no exista. sin son las carpetas que el servidor ya sabe que no
// lo tienen (el editor, donde la ruta puede cambiar y las demás sí se piden).
export function montaEditorconfig(ta, ruta, base, alCambiar, signal, hay, sin) {
  const vistos = new Map()
  const pide = (dir) => {
    if (sin?.includes(dir) || (hay && !Object.hasOwn(hay, dir))) return ''
    if (!vistos.has(dir)) {
      const donde = [...(dir ? dir.split('/') : []), '.editorconfig'].map(encodeURIComponent).join('/')
      vistos.set(
        dir,
        fetch(hay ? hay[dir] : `${base}/crudo/${donde}`, { redirect: 'error', signal })
          .then((r) => (r.ok && !(Number(r.headers.get('content-length')) > TOPE_TEXTO) ? r.text() : ''))
          .catch(() => ''),
      )
    }
    return vistos.get(dir)
  }
  let turno = 0
  const mira = async () => {
    const mio = ++turno
    const p = ruta.value.trim()
    const archivos = []
    for (const dir of carpetas(p)) {
      const texto = await pide(dir)
      if (mio !== turno || signal.aborted) return
      if (!texto) continue
      archivos.unshift({ dir, texto })
      if (lee(texto).raiz) break
    }
    const { estilo, ancho } = p ? sangriaDe(archivos, p) : { estilo: '', ancho: 0 }
    ta.dataset.ecEstilo = estilo
    ta.dataset.ecAncho = ancho || ''
    ta.style.tabSize = ancho || ''
    alCambiar()
  }
  ruta.addEventListener('change', mira, { signal })
  mira()
}
