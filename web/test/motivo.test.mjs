import { test } from 'node:test'
import assert from 'node:assert/strict'
import { consulta, recuerdaMotivos, dice, sello } from '../src/js/motivo.js'

globalThis.document = { documentElement: { lang: 'es' } } // lo que se comprueba son los textos en español

const tpl = '/e/p/cambio/2/motivo.json?archivo={path}&linea={line}&lado={side}'
const archivo = { path: 'src/nuevo nombre.go', old_path: 'src/viejo.go' }

test('las añadidas se preguntan por el lado nuevo y las demás por el viejo, con la ruta de antes', () => {
  const add = consulta(tpl, archivo, { tipo: 'add', viejo: 0, nuevo: 7 })
  assert.equal(add.url, '/e/p/cambio/2/motivo.json?archivo=src%2Fnuevo%20nombre.go&linea=7&lado=nuevo')
  for (const tipo of ['del', 'ctx']) {
    assert.equal(consulta(tpl, archivo, { tipo, viejo: 4, nuevo: 9 }).url, '/e/p/cambio/2/motivo.json?archivo=src%2Fviejo.go&linea=4&lado=viejo')
  }
  assert.match(consulta(tpl, { path: 'a.go' }, { tipo: 'del', viejo: 1, nuevo: 0 }).url, /archivo=a\.go&linea=1&lado=viejo$/)
})

test('una plantilla sin {side} solo pregunta por las añadidas', () => {
  const corta = '/why?path={path}&line={line}'
  assert.equal(consulta(corta, { path: 'a.go' }, { tipo: 'add', viejo: 0, nuevo: 3 }).url, '/why?path=a.go&line=3')
  assert.equal(consulta(corta, { path: 'a.go' }, { tipo: 'ctx', viejo: 3, nuevo: 3 }), null)
  assert.equal(consulta('', { path: 'a.go' }, { tipo: 'add', viejo: 0, nuevo: 3 }), null)
  assert.equal(consulta(tpl, { path: 'a.go' }, null), null)
})

test('las añadidas comparten una respuesta y un 404 del lado viejo vale para todo el archivo', async () => {
  const pedidas = []
  const motivo = recuerdaMotivos(async (url) => {
    pedidas.push(url)
    if (url.includes('lado=viejo')) throw { status: 404 }
    return { tx: 2 }
  })
  const de = (tipo, viejo, nuevo) => consulta(tpl, { path: 'a.go' }, { tipo, viejo, nuevo })
  assert.deepEqual(await motivo(de('add', 0, 1)), { tx: 2 })
  assert.deepEqual(await motivo(de('add', 0, 2)), { tx: 2 })
  assert.equal(await motivo(de('del', 1, 0)), null)
  assert.equal(await motivo(de('ctx', 5, 6)), null)
  assert.equal(pedidas.length, 2)
})

test('un fallo pasajero no se recuerda y cancelar se propaga', async () => {
  let veces = 0
  const motivo = recuerdaMotivos(async () => {
    veces++
    if (veces === 1) throw { status: 502 }
    if (veces === 2) throw Object.assign(new Error('cancelada'), { name: 'AbortError' })
    return { tx: 1 }
  })
  const c = consulta(tpl, { path: 'a.go' }, { tipo: 'del', viejo: 1, nuevo: 0 })
  assert.equal(await motivo(c), null)
  await assert.rejects(() => motivo(c), { name: 'AbortError' })
  assert.deepEqual(await motivo(c), { tx: 1 })
})

test('en una comparación cada línea añadida se pregunta aparte', () => {
  const rango = '/e/p/diff-rango/@1..@3/motivo.json?archivo={path}&linea={line}&lado={side}&cada=linea'
  const a = consulta(rango, { path: 'a.go' }, { tipo: 'add', viejo: 0, nuevo: 1 })
  const b = consulta(rango, { path: 'a.go' }, { tipo: 'add', viejo: 0, nuevo: 2 })
  assert.notEqual(a.clave, b.clave)
})

test('lo añadido por una propuesta se dice como de la propuesta, no de un @N', async () => {
  const d = { propuesta: 7, agent: 'ana', motive: 'añade la guía' }
  const motivo = recuerdaMotivos(async () => d)
  assert.equal(await motivo(consulta(tpl, { path: 'a.go' }, { tipo: 'add', viejo: 0, nuevo: 1 })), d)
  assert.equal(sello(d), 'Propuesta #7')
  assert.equal(sello({ tx: 4 }), '@4')
  assert.equal(dice(d, 'add', 2), 'Línea 2, añadida: de la propuesta #7, abierta por ana: añade la guía')
})

test('lo que se oye dice la línea, el @N, quién y por qué', () => {
  assert.equal(dice({ tx: 8, agent: 'ana', motive: 'arregla el tope' }, 'del', 12), 'Línea 12, eliminada: escrita en @8 por ana: arregla el tope')
  assert.equal(dice({ tx: 3, agent: '', motive: '' }, 'add', 1), 'Línea 1, añadida: escrita en @3 por un agente')
})

test('una ruta hostil no se cuela en la dirección ni en lo que se oye', () => {
  const path = 'a&lado=viejo#{line}{side}$&?<img src=x>.go'
  const c = consulta(tpl, { path }, { tipo: 'add', viejo: 0, nuevo: 7 })
  const u = new URL(c.url, 'https://jighub.test')
  assert.deepEqual([...u.searchParams], [['archivo', path], ['linea', '7'], ['lado', 'nuevo']])
  assert.equal(u.hash, '')
})

test('una respuesta que no es un motivo no se enseña ni se recuerda', async () => {
  let veces = 0
  const motivo = recuerdaMotivos(async () => [null, '<html>', { tx: '1' }, { propuesta: {} }, { tx: 5 }][veces++])
  const c = consulta(tpl, { path: 'a.go' }, { tipo: 'add', viejo: 0, nuevo: 1 })
  for (let i = 0; i < 4; i++) assert.equal(await motivo(c), null)
  assert.deepEqual(await motivo(c), { tx: 5 })
})
