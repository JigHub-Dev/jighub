// El resumen de revisión (resumen.json) en el diff: de dónde se pide, cómo se dice y a qué fila lleva cada definición. Sin DOM.
import { K } from './dos-columnas.js'
import { tx } from './idioma.js'

// urlResumen: lo tienen el diff de un @N, el de una propuesta (también el de «desde la versión»), el de comparar (dentro de un
// tronco o entre dos) sin carpeta elegida y el de comparar proyectos; si no, ''.
export function urlResumen(src) {
  const rango = /^(.*\/diff-rango\/(?:[^/@?]*@)?\d+\.\.(?:[^/@?]*@)?\d+)$/.exec(src || '')
  if (rango) return `${rango[1]}/resumen.json`
  const proyectos = /^(.*\/comparar-con)\/diff\.json(\?.*)?$/.exec(src || '')
  if (proyectos) return `${proyectos[1]}/resumen.json${proyectos[2] || ''}`
  const m = /^(.*\/(?:cambio|propuestas)\/\d+)\/diff\.json(\?.*)?$/.exec(src || '')
  return m ? `${m[1]}/resumen.json${m[2] || ''}` : ''
}

// Cada señal: [lo que se escribe en el filtro, lo que se lee].
export const RIESGOS = {
  zone: ['zona', () => tx('Protected zone', 'Zona protegida')],
  policy: ['politica', () => tx('Changes who tests or approves', 'Cambia quién prueba o aprueba')],
  no_tests: ['sin-pruebas', () => tx('No tests touched', 'Sin pruebas tocadas')],
  test_removed: ['quita-pruebas', () => tx('Removes tests', 'Quita pruebas')],
  hidden_chars: ['ocultos', () => tx('Hidden characters', 'Caracteres ocultos')],
  binary: ['binario', () => tx('Binary', 'Binario')],
  lockfile: ['candado', () => tx('Dependency lockfile', 'Candado de dependencias')],
  generated: ['generado', () => tx('Generated', 'Generado')],
  not_analyzed: ['sin-analizar', () => tx('Contents not analyzed', 'Sin analizar por dentro')],
}
export const nombreRiesgo = (s) => RIESGOS[s]?.[1]() || s

// Cuánto pide un archivo que se mire antes: la señal más urgente manda y, entre iguales, las definiciones que quita o cambia
// de firma. Generados y candados, al final. A más alto, antes.
const PESO = { zone: 90, policy: 80, hidden_chars: 70, test_removed: 60, no_tests: 50, not_analyzed: 40, binary: 30, lockfile: -20, generated: -30 }
export function urgencia(dicho) {
  if (!dicho) return 0
  const pesos = dicho.risks.map((r) => PESO[r] || 0)
  const rompe = dicho.definitions.filter((d) => d.what === 'removed' || d.what === 'signature' || d.what === 'moved').length
  const base = pesos.length ? (pesos.some((p) => p > 0) ? Math.max(...pesos) : Math.min(...pesos)) : 0
  return base + Math.min(rompe, 9)
}

// porUrgencia ordena las posiciones de la lista sin mover entre sí las que empatan.
export const porUrgencia = (vis, files, datos) => [...vis].sort((a, b) => urgencia(datos.porRuta.get(files[b].path)) - urgencia(datos.porRuta.get(files[a].path)) || a - b)

const QUE = {
  removed: () => tx('Removed', 'Quitada'),
  moved: () => tx('Moved', 'Movida'),
  signature: () => tx('Signature changed', 'Cambia la firma'),
  changed: () => tx('Changed', 'Cambiada'),
  added: () => tx('New', 'Nueva'),
}
export const queDef = (d) => QUE[d.what]?.() || d.what
export const nombreDef = (d) => (d.scope ? `${d.scope}.${d.name}` : d.name)

// A qué línea de este archivo lleva una definición: la quitada o movida, donde estaba; las demás, donde queda.
export const lineaDef = (d) => (d.what === 'removed' || d.what === 'moved' ? ['o', d.old_line || d.line || 0] : ['n', d.line || 0])

// filaDeLinea: la posición en las filas del diff de esa línea o, si el diff no la trae (la declaración de una función cambiada
// suele quedar fuera), de la primera que viene después; -1 si no hay ninguna.
export function filaDeLinea(raw, lado, n) {
  if (!n) return -1
  const col = lado === 'o' ? 1 : 2
  const sobra = lado === 'o' ? K.add : K.del
  return raw.findIndex((r) => (r[0] === K.ctx || r[0] === K.add || r[0] === K.del) && r[0] !== sobra && r[col] >= n)
}

const CLAVE = 'jighub_diff_resumen'

// Si la persona dejó el resumen a la vista. Sin almacén (bloqueado o lleno) no.
export function leeResumen(almacen = () => localStorage) {
  try {
    return almacen().getItem(CLAVE) === 'si'
  } catch {
    return false
  }
}

export function guardaResumen(puesto, almacen = () => localStorage) {
  try {
    almacen().setItem(CLAVE, puesto ? 'si' : 'no')
  } catch {
    // no se recuerda, pero la elección vale mientras la página siga abierta
  }
}
