// Al navegar con hx-boost, lo de la página anterior no puede pisar la nueva. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { conservaIsla, creaNavegacion, sueltaPeticiones, devuelveFoco, enfocaError, errorTrasEnvio } from '../src/js/navegacion.js'

const nodo = (dataset, hxGet = null) => ({ dataset, getAttribute: (a) => (a === 'hx-get' ? hxGet : null) })
const sondeo = (proyecto, montada) =>
  nodo({ island: 'vivo-sse', ...(montada ? { montada: '1' } : {}) }, `/equipo/${proyecto}/enjambre/vivo`)

test('el sondeo de otra página no se conserva al fundir: pediría para siempre lo del proyecto anterior', () => {
  assert.equal(conservaIsla(sondeo('jighub', true), sondeo('acuario')), false)
})

test('lo que se refresca por SSE se repinta aunque sea la misma isla con la misma URL: si no, la franja pide y tira la respuesta', () => {
  assert.equal(conservaIsla(sondeo('jighub', true), sondeo('jighub')), false)
})

test('una isla montada se conserva solo si la nueva es la misma isla con la misma fuente', () => {
  const diff = (src, montada) => nodo({ island: 'diff', src, ...(montada ? { montada: '1' } : {}) })
  assert.equal(conservaIsla(diff('/cambio/1', true), diff('/cambio/1')), true)
  assert.equal(conservaIsla(diff('/cambio/1', true), diff('/cambio/2')), false)
  assert.equal(conservaIsla(diff('/cambio/1'), diff('/cambio/1')), false, 'sin montar no hay nada que conservar')
  assert.equal(conservaIsla(nodo({ island: 'archivo', montada: '1' }), nodo({})), false, 'un nodo cualquiera no hereda la isla')
  assert.equal(conservaIsla({}, nodo({})), false, 'los nodos de texto no tienen dataset')
})

test('el árbol que aún no pidió sus entradas no se conserva: se quedaría vacío o con la dirección de otra página', () => {
  const arbol = (pendiente) => ({ ...nodo({ island: 'arbol', src: '/p|punta', montada: '1' }), querySelector: (s) => (s === '[data-pide]' && pendiente ? {} : null) })
  const nuevo = nodo({ island: 'arbol', src: '/p|punta' })
  assert.equal(conservaIsla(arbol(true), nuevo), false)
  assert.equal(conservaIsla(arbol(false), nuevo), true, 'ya lleno se queda, aunque la página nueva lo traiga vacío')
})

test('una isla sin fuente se repinta: lo que trae el servidor es la única forma de actualizarla', () => {
  assert.equal(conservaIsla(nodo({ island: 'simbolos', montada: '1' }), nodo({ island: 'simbolos' })), false)
  assert.equal(conservaIsla(nodo({ island: 'paleta', montada: '1' }, '/x'), nodo({ island: 'paleta' }, '/x')), true, 'con hx-get sí hay fuente')
})

function xhr() {
  const oyentes = []
  return {
    abortada: false,
    addEventListener: (_, f) => oyentes.push(f),
    abort() {
      this.abortada = true
    },
    termina: () => oyentes.forEach((f) => f()),
  }
}

test('una respuesta que llega después de navegar no se aplica: la lectura en vuelo se aborta', () => {
  const body = {}
  const n = creaNavegacion({ body })
  const pide = (target, verb = 'get') => {
    const x = xhr()
    n.enviada({ detail: { xhr: x, target, requestConfig: { verb } } })
    return x
  }
  const sondeoViejo = pide({})
  const formulario = pide({}, 'post')
  const navegacion = pide(body)
  const terminada = pide({})
  terminada.termina()

  n.cambia({ detail: { shouldSwap: true, target: {} } }) // un fragmento no es un cambio de página
  assert.equal(sondeoViejo.abortada, false)

  n.cambia({ detail: { shouldSwap: true, target: body } })
  assert.equal(sondeoViejo.abortada, true)
  assert.equal(formulario.abortada, false, 'lo que la persona envió no se corta')
  assert.equal(navegacion.abortada, false)
  assert.equal(terminada.abortada, false)
  assert.equal(n.pendientes(), 0)
})

test('si el envío quitó el botón pulsado, el foco va al contenido; una lectura o un foco vivo no se tocan', () => {
  const prueba = (verbo, conFoco) => {
    let veces = 0
    const body = {}
    const doc = { body, activeElement: conFoco ? {} : body, getElementById: (id) => (id === 'contenido' ? { focus: () => veces++ } : null) }
    devuelveFoco({ detail: { requestConfig: { verb: verbo } } }, doc)
    return veces
  }
  assert.equal(prueba('post', false), 1)
  assert.equal(prueba('get', false), 0)
  assert.equal(prueba('post', true), 0)
})

function conErrores({ campo, resumen, activo = null } = {}) {
  const enfocados = []
  const control = (nombre, tabIndex) => tabIndex === undefined ? null : { nombre, tabIndex, focus() { enfocados.push(this) } }
  const c = control('campo', campo)
  const r = control('resumen', resumen)
  return { enfocados, campo: c, resumen: r, doc: { activeElement: activo, querySelector: (s) => (s === '.form-errores' ? r : c) } }
}

test('tras un envío rechazado el foco va al campo con error o, sin él, al resumen', () => {
  const a = conErrores({ campo: 0, resumen: -1 })
  enfocaError(a.doc)
  assert.deepEqual(a.enfocados, [a.campo])
  assert.equal(a.campo.tabIndex, 0, 'un campo ya enfocable no cambia')
  const b = conErrores({ resumen: -1 })
  enfocaError(b.doc)
  assert.deepEqual(b.enfocados, [b.resumen])
  assert.equal(b.resumen.tabIndex, -1)
  const c = conErrores({ campo: 0, activo: { getAttribute: () => 'true' } })
  enfocaError(c.doc)
  assert.deepEqual(c.enfocados, [], 'quien ya está en un campo con error se queda')
  enfocaError(conErrores().doc)
})

test('solo el 422 de un formulario enviado mueve el foco, no una vista previa ni un sondeo', () => {
  const de = (status, type) => ({ detail: { xhr: { status }, requestConfig: { triggeringEvent: type && { type } } } })
  for (const e of [de(200, 'submit'), de(422, 'click'), de(422, 'load'), de(422), { detail: {} }]) {
    const a = conErrores({ campo: 0 })
    errorTrasEnvio(e, a.doc)
    assert.deepEqual(a.enfocados, [])
  }
  const a = conErrores({ campo: 0 })
  errorTrasEnvio(de(422, 'submit'), a.doc)
  assert.deepEqual(a.enfocados, [a.campo])
})

test('el elemento que sondeaba y el morph reutilizó se vuelve a mirar: suelta el temporizador de la página anterior', () => {
  const vistos = []
  const htmx = { process: (n) => vistos.push(n) }
  const reutilizado = { 'htmx-internal-data': { path: '/equipo/a/cola/vivo' } }
  sueltaPeticiones(reutilizado, htmx)
  sueltaPeticiones({ 'htmx-internal-data': {} }, htmx)
  sueltaPeticiones({}, htmx)
  assert.deepEqual(vistos, [reutilizado])
})

test('no se pinta lo pedido desde otra página, por un elemento que ya no está o con el destino cambiado', () => {
  const body = {}
  const pinta = ({ navega, elt = { isConnected: true, getAttribute: () => '#vivo' }, id = 'vivo' }) => {
    const n = creaNavegacion({ body })
    const x = xhr()
    const requestConfig = { verb: 'get', elt }
    n.enviada({ detail: { xhr: x, target: { id: 'vivo' }, requestConfig } })
    if (navega) n.corta()
    const detail = { xhr: x, target: { id }, shouldSwap: true, requestConfig }
    n.cambia({ detail })
    return detail.shouldSwap
  }
  assert.equal(pinta({}), true)
  assert.equal(pinta({ navega: true }), false)
  assert.equal(pinta({ elt: { isConnected: false, getAttribute: () => null } }), false)
  assert.equal(pinta({ id: 'otro' }), false)
})
