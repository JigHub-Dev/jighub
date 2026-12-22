// Al navegar con hx-boost, lo de la página anterior no puede pisar la nueva. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { conservaIsla, creaNavegacion, devuelveFoco } from '../src/js/navegacion.js'

const nodo = (dataset, hxGet = null) => ({ dataset, getAttribute: (a) => (a === 'hx-get' ? hxGet : null) })
const sondeo = (proyecto, montada) =>
  nodo({ island: 'vivo-sse', ...(montada ? { montada: '1' } : {}) }, `/equipo/${proyecto}/enjambre/vivo`)

test('el sondeo de otra página no se conserva al fundir: pediría para siempre lo del proyecto anterior', () => {
  assert.equal(conservaIsla(sondeo('jighub', true), sondeo('acuario')), false)
  assert.equal(conservaIsla(sondeo('jighub', true), sondeo('jighub')), true)
})

test('una isla montada se conserva solo si la nueva es la misma isla con la misma fuente', () => {
  const diff = (src, montada) => nodo({ island: 'diff', src, ...(montada ? { montada: '1' } : {}) })
  assert.equal(conservaIsla(diff('/cambio/1', true), diff('/cambio/1')), true)
  assert.equal(conservaIsla(diff('/cambio/1', true), diff('/cambio/2')), false)
  assert.equal(conservaIsla(diff('/cambio/1'), diff('/cambio/1')), false, 'sin montar no hay nada que conservar')
  assert.equal(conservaIsla(nodo({ island: 'archivo', montada: '1' }), nodo({})), false, 'un nodo cualquiera no hereda la isla')
  assert.equal(conservaIsla({}, nodo({})), false, 'los nodos de texto no tienen dataset')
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
