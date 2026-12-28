// Los botones con hx-confirm preguntan antes de enviar su formulario. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { confirmaEnvio, confirmaHtmx } from '../src/js/confirmar.js'
import { opcionesDelBoton, pregunta, preguntaPorBoton } from '../src/js/pregunta.js'

function envio(atributos) {
  const e = {
    parado: false,
    enviado: true,
    reenvios: [],
    target: { requestSubmit: (b) => e.reenvios.push(b) },
    submitter: atributos && {
      isConnected: true,
      getAttribute: (a) => atributos[a] ?? null,
      matches: (sel) => sel.split(',').some((s) => s.slice(1, -1) in atributos),
    },
    preventDefault: () => (e.enviado = false),
    stopImmediatePropagation: () => (e.parado = true),
  }
  return e
}

test('si se dice que no, el formulario no se envía ni lo ve htmx', async () => {
  const vistas = []
  const e = envio({ 'hx-confirm': '¿Borrar?' })
  await confirmaEnvio(e, async (t) => (vistas.push(t), false))
  assert.deepEqual(vistas, ['¿Borrar?'])
  assert.equal(e.enviado, false)
  assert.equal(e.parado, true)
  assert.deepEqual(e.reenvios, [])
})

test('si se dice que sí, se envía una vez con el mismo botón y sin volver a preguntar', async () => {
  const e = envio({ 'hx-confirm': '¿Borrar?' })
  let veces = 0
  const si = async () => (veces++, true)
  const segundo = { ...envio(null), submitter: e.submitter }
  let siguio = false
  e.target.requestSubmit = (b) => {
    e.reenvios.push(b)
    segundo.preventDefault = () => assert.fail('el segundo envío no se para')
    confirmaEnvio(segundo, si)
    siguio = true
  }
  await confirmaEnvio(e, si)
  assert.deepEqual(e.reenvios, [e.submitter])
  assert.equal(siguio, true)
  assert.equal(veces, 1)
  // La próxima vez se pregunta de nuevo.
  await confirmaEnvio(envioCon(e.submitter), async () => (veces++, false))
  assert.equal(veces, 2)
})

function envioCon(boton) {
  return { ...envio(null), submitter: boton }
}

test('sin pregunta, sin botón o con petición propia (la pregunta htmx) no se pregunta', async () => {
  for (const e of [envio({}), envio(null), envio({ 'hx-confirm': '¿Borrar?', 'hx-post': '/x' })]) {
    await confirmaEnvio(e, () => assert.fail('no debía preguntar'))
    assert.equal(e.enviado, true)
  }
})

test('la petición de htmx con pregunta espera la respuesta; sin pregunta sigue su camino', async () => {
  const pide = (question) => {
    const e = { parado: false, pedida: [], preventDefault: () => (e.parado = true) }
    e.detail = { question, elt: {}, issueRequest: (v) => e.pedida.push(v) }
    return e
  }
  const no = pide('¿Quitar?')
  await confirmaHtmx(no, async () => false)
  assert.deepEqual([no.parado, no.pedida], [true, []])
  const si = pide('¿Quitar?')
  await confirmaHtmx(si, async () => true)
  assert.deepEqual([si.parado, si.pedida], [true, [true]])
  const nada = pide(null)
  await confirmaHtmx(nada, () => assert.fail('no debía preguntar'))
  assert.equal(nada.parado, false)
})

test('el botón de aceptar dice lo que se va a hacer, no el estado que enseña el botón', () => {
  const estrella = { textContent: ' Destacado  1 ', getAttribute: (a) => (a === 'data-aceptar' ? 'Quitar la estrella' : null) }
  assert.equal(opcionesDelBoton(estrella).aceptar, 'Quitar la estrella')
  assert.equal(opcionesDelBoton({ textContent: ' Borrar  la lista ', getAttribute: () => null }).aceptar, 'Borrar la lista')
})

// Un documento de mentira: lo justo para ver qué se mete en el diálogo.
function documentoFalso(plantillas) {
  const dialogos = []
  const nodo = (tag) => ({ tag, hijos: [], setAttribute() {}, addEventListener() {}, focus() {}, showModal() {}, append(...n) { this.hijos.push(...n) } })
  globalThis.document = {
    documentElement: { lang: 'es' },
    createElement: nodo,
    getElementById: (id) => plantillas[id] ?? null,
    body: { append: (d) => dialogos.push(d) },
  }
  return dialogos
}

test('la pregunta de un botón con data-detalle lleva lo de su plantilla, antes de los botones', () => {
  const lista = { tag: 'ul' }
  const dialogos = documentoFalso({ 'dejado-1': { content: { cloneNode: (hondo) => (assert.equal(hondo, true), lista) } } })
  preguntaPorBoton('¿Quitar?', { textContent: 'Quitar', getAttribute: (a) => (a === 'data-detalle' ? 'dejado-1' : null) })
  const [p, medio, acciones] = dialogos[0].hijos
  assert.equal(p.textContent, '¿Quitar?')
  assert.equal(medio, lista)
  assert.equal(acciones.className, 'form-acciones')
  pregunta('¿Sin más?')
  assert.equal(dialogos[1].hijos.length, 2)
  delete globalThis.document
})
