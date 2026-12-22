// Diff en dos columnas: qué línea va frente a cuál y qué se recuerda. Sin DOM, para poder probarlo.

// Los tipos de fila de la isla del diff. Una fila es [tipo, númeroViejo, númeroNuevo, texto, ...].
export const K = { ctx: 0, add: 1, del: 2, hunk: 3, pliegue: 4, meta: 5 }

// pares: una entrada [viejo, nuevo] por fila visual, con índices de `rows` y -1 donde queda hueco. Contexto, tramos y pliegues
// van [i, i]. de[i] es la fila visual de rows[i]. En un bloque de cambios, la primera quitada va frente a la primera añadida;
// el aviso de «sin salto de línea» sigue a su línea, en su columna.
export function empareja(rows) {
  const pares = []
  const de = new Array(rows.length)
  let quitadas = [], anadidas = [], ultimo = null
  const pon = (o, n) => {
    if (o >= 0) de[o] = pares.length
    if (n >= 0) de[n] = pares.length
    pares.push([o, n])
  }
  const cierra = () => {
    const largo = Math.max(quitadas.length, anadidas.length)
    for (let j = 0; j < largo; j++) pon(j < quitadas.length ? quitadas[j] : -1, j < anadidas.length ? anadidas[j] : -1)
    quitadas = []
    anadidas = []
    ultimo = null
  }
  for (let i = 0; i < rows.length; i++) {
    const t = rows[i][0]
    if (t === K.del) {
      if (anadidas.length) cierra() // otra tanda de cambios, sin contexto en medio
      quitadas.push(i)
      ultimo = quitadas
    } else if (t === K.add) {
      anadidas.push(i)
      ultimo = anadidas
    } else if (t === K.meta && ultimo) ultimo.push(i)
    else {
      cierra()
      pon(i, i)
    }
  }
  cierra()
  return { pares, de }
}

// La fila de `rows` de un par en la columna pedida ('o' o 'n'); si ahí hay hueco, la de la otra.
export const enColumna = ([o, n], lado) => (lado === 'o' ? (o >= 0 ? o : n) : n >= 0 ? n : o)

// Un archivo añadido o eliminado dejaría una columna vacía: se ve unificado.
export const admiteDos = (archivo) => archivo.op !== 'add' && archivo.op !== 'delete'

const CLAVE = 'jighub_diff'

// El diseño elegido: 'dos' o 'uni'. Sin almacén (bloqueado o lleno) vale el unificado.
export function leeModo(almacen = () => localStorage) {
  try {
    return almacen().getItem(CLAVE) === 'dos' ? 'dos' : 'uni'
  } catch {
    return 'uni'
  }
}

export function guardaModo(modo, almacen = () => localStorage) {
  try {
    almacen().setItem(CLAVE, modo)
  } catch {
    // no se recuerda, pero la elección vale mientras la página siga abierta
  }
}
