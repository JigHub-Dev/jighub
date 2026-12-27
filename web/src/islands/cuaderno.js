// Cuadernos .ipynb por celdas, dentro del editor de archivos (edicion.js). El cuadro con el JSON sigue siendo lo que se guarda:
// aquí solo se reescribe el texto de la celda que cambia y todo lo demás (metadatos, salidas, orden de claves, formato de los
// números) queda como estaba, carácter por carácter. Nada se ejecuta y lo del archivo solo se pinta como texto.

import { tx, txn } from '../js/idioma.js'
import { teclas } from './teclas.js'

export const MAX_CELDAS = 500
export const ESQUELETO = '{\n "cells": [],\n "metadata": {},\n "nbformat": 4,\n "nbformat_minor": 5\n}\n'

// ---------- leer el JSON sin perder su forma ----------

const salta = (t, i) => {
  while (t[i] === ' ' || t[i] === '\n' || t[i] === '\r' || t[i] === '\t') i++
  return i
}

const finCadena = (t, i) => {
  for (let j = t.indexOf('"', i + 1); j >= 0; j = t.indexOf('"', j + 1)) {
    let barras = 0
    while (t[j - 1 - barras] === '\\') barras++
    if (barras % 2 === 0) return j + 1
  }
  return t.length
}

function finValor(t, i) {
  if (t[i] === '"') return finCadena(t, i)
  if (t[i] === '{' || t[i] === '[') {
    let hondo = 0
    for (; i < t.length; i++) {
      const c = t[i]
      if (c === '"') i = finCadena(t, i) - 1
      else if (c === '{' || c === '[') hondo++
      else if ((c === '}' || c === ']') && --hondo === 0) return i + 1
    }
    return t.length
  }
  while (i < t.length && !',]} \t\r\n'.includes(t[i])) i++
  return i
}

// hijos da los valores directos de un objeto o de una lista con su sitio en el texto. Solo con JSON ya validado.
function hijos(t, i) {
  const objeto = t[i] === '{'
  const cierre = objeto ? '}' : ']'
  const fuera = []
  i = salta(t, i + 1)
  while (i < t.length && t[i] !== cierre) {
    let clave
    if (objeto) {
      const f = finCadena(t, i)
      clave = JSON.parse(t.slice(i, f))
      i = salta(t, salta(t, f) + 1)
    }
    const fin = finValor(t, i)
    fuera.push({ clave, ini: i, fin })
    i = salta(t, fin)
    if (t[i] === ',') i = salta(t, i + 1)
  }
  return fuera
}

// Con claves repetidas vale la última, como en JSON.parse.
const miembro = (lista, clave) => lista.findLast((m) => m.clave === clave)

const sangriaEn = (t, i) => /^[ \t]*/.exec(t.slice(t.lastIndexOf('\n', i) + 1, i))[0]

const fuenteDe = (s) => (typeof s === 'string' ? s : Array.isArray(s) && s.every((l) => typeof l === 'string') ? s.join('') : null)

// leeCuaderno devuelve {doc} o {error}: por qué este texto no se puede editar por celdas.
export function leeCuaderno(entrada) {
  const texto = entrada.trim() ? entrada : ESQUELETO
  const desde = texto.charCodeAt(0) === 0xfeff ? 1 : 0
  let datos
  try {
    datos = JSON.parse(texto.slice(desde))
  } catch (e) {
    return { error: tx('The JSON isn’t valid: ', 'El JSON no es válido: ') + e.message }
  }
  if (!datos || !Array.isArray(datos.cells) || typeof datos.nbformat !== 'number') return { error: tx('This doesn’t look like a Jupyter notebook: “cells” or “nbformat” is missing.', 'No parece un cuaderno de Jupyter: faltan «cells» o «nbformat».') }
  if (datos.nbformat !== 4) return { error: tx(`Only nbformat 4 notebooks can be edited by cell, and this one is ${datos.nbformat}.`, `Por celdas solo se editan los cuadernos nbformat 4, y este es ${datos.nbformat}.`) }
  if (datos.cells.length > MAX_CELDAS) return { error: tx(`It has ${datos.cells.length} cells: editing by cell works up to ${MAX_CELDAS}.`, `Tiene ${datos.cells.length} celdas: por celdas se editan hasta ${MAX_CELDAS}.`) }
  if (datos.cells.some((c) => !c || typeof c !== 'object' || Array.isArray(c))) return { error: tx('One of the cells isn’t an object.', 'Alguna celda no es un objeto.') }

  const lista = miembro(hijos(texto, salta(texto, desde)), 'cells')
  const sitios = hijos(texto, lista.ini)
  const compacto = !texto.trimEnd().includes('\n')
  const unidad = compacto ? '' : /\n([ \t]+)"/.exec(texto)?.[1] || ' '
  const deLaLista = sangriaEn(texto, lista.ini)

  const entre = sitios.map((s, k) => texto.slice(k ? sitios[k - 1].fin : lista.ini + 1, s.ini))
  const cola = sitios.length ? texto.slice(sitios.at(-1).fin, lista.fin - 1) : compacto ? '' : '\n' + deLaLista
  const primero = sitios.length ? entre[0] : compacto ? '' : '\n' + deLaLista + unidad
  const sangria = primero.slice(primero.lastIndexOf('\n') + 1)
  const separa = entre[1] ?? (compacto ? ',' : ',\n' + sangria)

  const celdas = sitios.map((s, k) => {
    const c = datos.cells[k]
    const fuente = fuenteDe(c.source)
    return {
      crudo: texto.slice(s.ini, s.fin),
      // lo del archivo puede ser cualquier JSON: {"toString": 1} no se puede convertir a texto
      tipo: typeof c.cell_type === 'string' ? c.cell_type : '',
      fuente,
      original: fuente,
      salidas: Array.isArray(c.outputs) ? c.outputs.length : 0,
      id: c.id,
    }
  })
  return {
    doc: {
      antes: texto.slice(0, lista.ini + 1),
      despues: texto.slice(lista.fin - 1),
      entero: texto,
      habia: sitios.length,
      entre,
      primero,
      separa,
      cola,
      compacto,
      unidad,
      sangria,
      conIds: typeof datos.nbformat_minor === 'number' && datos.nbformat_minor >= 5,
      celdas,
    },
  }
}

// ---------- escribir ----------

// Las líneas de nbformat: cada una con su salto, menos la última.
export const partes = (texto) => texto.match(/[^\n]*\n|[^\n]+$/g) || []

function fuenteJSON(texto, previo, sangria, doc) {
  if (previo.startsWith('"')) return JSON.stringify(texto)
  const lineas = partes(texto).map((l) => JSON.stringify(l))
  if (!lineas.length) return '[]'
  if (doc.compacto) return '[' + lineas.join(',') + ']'
  return '[\n' + lineas.map((l) => sangria + doc.unidad + l).join(',\n') + '\n' + sangria + ']'
}

function textoCelda(doc, c) {
  if (c.fuente === c.original) return c.crudo
  c.sitio ||= miembro(hijos(c.crudo, 0), 'source')
  const { ini, fin } = c.sitio
  return c.crudo.slice(0, ini) + fuenteJSON(c.fuente, c.crudo.slice(ini, fin), sangriaEn(c.crudo, ini), doc) + c.crudo.slice(fin)
}

export function escribeCuaderno(doc) {
  if (!doc.celdas.length) return doc.habia ? doc.antes + doc.despues : doc.entero
  let fuera = doc.antes
  doc.celdas.forEach((c, k) => {
    fuera += (k ? (doc.entre[k] ?? doc.separa) : doc.primero) + textoCelda(doc, c)
  })
  return fuera + doc.cola + doc.despues
}

function idNuevo(doc) {
  const usados = new Set(doc.celdas.map((c) => c.id))
  let id
  do id = Array.from(crypto.getRandomValues(new Uint8Array(4)), (b) => b.toString(16).padStart(2, '0')).join('')
  while (usados.has(id))
  return id
}

// nuevaCelda arma una celda vacía con las claves en el orden en que las escribe Jupyter.
export function nuevaCelda(doc, tipo) {
  const o = { cell_type: tipo }
  if (tipo === 'code') o.execution_count = null
  if (doc.conIds) o.id = idNuevo(doc)
  o.metadata = {}
  if (tipo === 'code') o.outputs = []
  o.source = []
  const crudo = doc.compacto ? JSON.stringify(o) : JSON.stringify(o, null, doc.unidad).replaceAll('\n', '\n' + doc.sangria)
  return { crudo, tipo, fuente: '', original: '', salidas: 0, id: o.id }
}

// mueve cambia de sitio una celda; false si ya está en el borde.
export function mueve(doc, de, paso) {
  const a = de + paso
  if (a < 0 || a >= doc.celdas.length) return false
  const [c] = doc.celdas.splice(de, 1)
  doc.celdas.splice(a, 0, c)
  return true
}

// ---------- la pantalla ----------

const nombres = () => ({ code: tx('Code', 'Código'), markdown: tx('Text', 'Texto'), raw: tx('Raw', 'Cruda') })
// El tipo lo escribe el archivo: «constructor» no es un tipo de celda.
export const nombreDe = (tipo) => (Object.hasOwn(nombres(), tipo) ? nombres()[tipo] : tx('Cell', 'Celda'))

const el = (tag, clase, texto) => {
  const n = document.createElement(tag)
  if (clase) n.className = clase
  if (texto !== undefined) n.textContent = texto
  return n
}

const boton = (texto, datos, etiqueta) => {
  const b = el('button', 'btn btn-pequeno', texto)
  b.type = 'button' // dentro del formulario: sin esto guardaría
  Object.assign(b.dataset, datos)
  if (etiqueta) b.setAttribute('aria-label', etiqueta)
  return b
}

const filas = (texto) => Math.min(Math.max(texto.split('\n').length, 2), 30)

const botonesDeAnadir = (pos) => {
  const d = el('div', 'nb-ed-mas')
  d.append(
    boton(tx('+ Code', '+ Código'), { anade: 'code', pos }, tx(`Add a code cell at position ${pos + 1}`, `Añadir una celda de código en la posición ${pos + 1}`)),
    boton(tx('+ Text', '+ Texto'), { anade: 'markdown', pos }, tx(`Add a text cell at position ${pos + 1}`, `Añadir una celda de texto en la posición ${pos + 1}`)),
  )
  return d
}

// montaCeldas pone junto al cuadro el conmutador «Celdas | JSON» y el editor por celdas. ruta es el campo de la ruta: solo
// aparece con un .ipynb.
export function montaCeldas(texto, ruta, signal) {
  const campo = texto.closest('.campo')
  const modos = el('div', 'ed-pestanas')
  modos.setAttribute('role', 'group')
  modos.setAttribute('aria-label', tx('How to edit the notebook', 'Cómo editar el cuaderno'))
  for (const [modo, nombre] of [['celdas', tx('Cells', 'Celdas')], ['json', 'JSON']]) {
    const b = el('button', 'ed-pestana', nombre)
    b.type = 'button'
    b.dataset.modo = modo
    modos.append(b)
  }
  const aviso = el('p', 'nb-ed-aviso')
  aviso.setAttribute('role', 'status')
  const lista = el('div', 'nb-ed')
  const caja = el('div', 'nb-ed')
  caja.append(modos, aviso, lista)
  campo.before(caja)

  let modo = 'celdas'
  let doc = null
  let quitada = null
  let propio = false

  const esCuaderno = () => /\.ipynb$/i.test(ruta.value.trim())

  const escribe = () => {
    propio = true
    texto.value = escribeCuaderno(doc)
    texto.dispatchEvent(new Event('input', { bubbles: true })) // la vista previa y la copia en el navegador
    propio = false
  }

  const di = (mensaje, deshacer) => {
    aviso.textContent = mensaje
    if (deshacer) aviso.append(boton(tx('Undo', 'Deshacer'), { deshacer: '1' }))
  }

  const tarjeta = (c, k) => {
    const n = k + 1
    const nombre = nombreDe(c.tipo)
    const s = el('section', 'nb-ed-celda')
    s.dataset.celda = k
    s.setAttribute('aria-label', tx(`Cell ${n}, ${nombre.toLowerCase()}`, `Celda ${n}, ${nombre.toLowerCase()}`))
    const cab = el('div', 'nb-ed-cab')
    cab.append(
      el('span', 'nb-ed-tipo', tx(`${nombre} · cell ${n}`, `${nombre} · celda ${n}`)),
      boton(tx('Up', 'Subir'), { sube: k }, tx(`Move cell ${n} up`, `Subir la celda ${n}`)),
      boton(tx('Down', 'Bajar'), { baja: k }, tx(`Move cell ${n} down`, `Bajar la celda ${n}`)),
      boton(tx('Remove', 'Quitar'), { quita: k }, tx(`Remove cell ${n}`, `Quitar la celda ${n}`)),
    )
    s.append(cab)
    if (c.fuente === null) s.append(el('p', 'nb-ed-nota', tx('This cell’s text isn’t in the expected form: change it in JSON.', 'El texto de esta celda no tiene la forma esperada: cámbialo en JSON.')))
    else {
      const t = el('textarea', 'entrada mono nb-ed-texto')
      t.value = c.fuente
      t.rows = filas(c.fuente)
      t.spellcheck = c.tipo === 'markdown'
      t.wrap = c.tipo === 'code' ? 'off' : 'soft'
      t.setAttribute('aria-label', tx(`${nombre} in cell ${n}`, `${nombre} de la celda ${n}`))
      // En una celda, el «archivo» que se escribe es Python (o el lenguaje del cuaderno) o Markdown.
      if (c.tipo !== 'raw') teclas(t, () => (c.tipo === 'code' ? 'celda.py' : 'celda.md'), signal)
      s.append(t)
    }
    if (c.salidas)
      s.append(el('p', 'nb-ed-nota', txn(c.salidas, ['%s output kept as it was when it ran: nothing runs here.', '%s outputs kept as they were when they ran: nothing runs here.'], ['%s salida que se conserva tal como quedó al ejecutarse: aquí no se ejecuta nada.', '%s salidas que se conservan tal como quedó al ejecutarse: aquí no se ejecuta nada.'])))
    s.append(botonesDeAnadir(n))
    return s
  }

  const pintaLista = () => {
    const ayuda = el('p', 'nb-ed-nota', tx('In a cell, Tab indents; to leave with the keyboard, press Esc and then Tab. Ctrl+Enter or ⌘+Enter saves.', 'En una celda, Tab inserta sangría; para salir con el teclado, pulsa Esc y después Tab. Ctrl+Intro o ⌘+Intro guarda.'))
    lista.replaceChildren(ayuda, botonesDeAnadir(0), ...doc.celdas.map(tarjeta))
    if (!doc.celdas.length) lista.append(el('p', 'nb-ed-nota', tx('The notebook has no cells yet.', 'El cuaderno no tiene celdas todavía.')))
  }

  // pinta deja a la vista lo que toca según la ruta y el modo; si el JSON no se puede leer, se queda en JSON y dice por qué.
  const pinta = () => {
    if (!esCuaderno()) {
      caja.hidden = true
      campo.hidden = false
      return
    }
    caja.hidden = false
    let porque = ''
    if (modo === 'celdas' && !doc) {
      const r = leeCuaderno(texto.value)
      if (r.error) {
        porque = r.error
        modo = 'json'
      } else {
        doc = r.doc
        pintaLista()
      }
    }
    for (const b of modos.children) b.setAttribute('aria-pressed', String(b.dataset.modo === modo))
    lista.hidden = modo !== 'celdas'
    campo.hidden = modo === 'celdas'
    if (porque) di(porque)
  }

  caja.addEventListener(
    'click',
    (e) => {
      const b = e.target.closest('button')
      if (!b) return
      const d = b.dataset
      if (d.modo) {
        modo = d.modo
        doc = null
        quitada = null
        di('')
        return pinta()
      }
      if (!doc) return
      let foco
      // El mismo tope que al leer: con una celda de más el cuaderno ya no se podría reabrir por celdas.
      if ((d.anade || d.deshacer) && doc.celdas.length >= MAX_CELDAS) return di(tx(`Editing by cell works up to ${MAX_CELDAS}: remove one to add another.`, `Por celdas se editan hasta ${MAX_CELDAS}: quita una para añadir otra.`), !!d.deshacer)
      if (d.anade) {
        const pos = Number(d.pos)
        doc.celdas.splice(pos, 0, nuevaCelda(doc, d.anade))
        foco = `[data-celda="${pos}"] textarea`
        di('')
      } else if (d.sube !== undefined || d.baja !== undefined) {
        const k = Number(d.sube ?? d.baja)
        const paso = d.sube !== undefined ? -1 : 1
        if (!mueve(doc, k, paso)) return
        foco = `[data-celda="${k + paso}"] [data-${paso < 0 ? 'sube' : 'baja'}]`
        di(tx(`Cell ${k + 1} is now cell ${k + paso + 1}.`, `La celda ${k + 1} pasó a ser la ${k + paso + 1}.`))
      } else if (d.quita !== undefined) {
        const k = Number(d.quita)
        quitada = { celda: doc.celdas.splice(k, 1)[0], pos: k }
        foco = '[data-deshacer]'
        di(tx(`Cell ${k + 1} removed.`, `Celda ${k + 1} quitada.`), true)
      } else if (d.deshacer && quitada) {
        doc.celdas.splice(quitada.pos, 0, quitada.celda)
        foco = `[data-celda="${quitada.pos}"] textarea`
        quitada = null
        di('')
      } else return
      escribe()
      pintaLista()
      caja.querySelector(foco)?.focus()
    },
    { signal },
  )

  lista.addEventListener(
    'input',
    (e) => {
      const s = e.target.closest('[data-celda]')
      if (!s || !doc) return
      doc.celdas[Number(s.dataset.celda)].fuente = e.target.value
      e.target.rows = filas(e.target.value)
      escribe()
    },
    { signal },
  )

  // Lo que cambia el cuadro desde fuera (una copia recuperada, «Descartar», escribir en JSON) se vuelve a leer.
  texto.addEventListener(
    'input',
    () => {
      if (propio) return
      doc = null
      quitada = null
      if (modo === 'celdas') {
        di('')
        pinta()
      }
    },
    { signal },
  )
  ruta.addEventListener('input', pinta, { signal })
  signal.addEventListener('abort', () => {
    caja.remove()
    campo.hidden = false
  })
  pinta()
}
