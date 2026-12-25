// Lógica de web/src/js/acceso.js: solo actúa con lo que dice el servidor. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { creaAcceso, olvida } from '../src/js/acceso.js'

function almacen(datos) {
  const m = new Map(Object.entries(datos))
  return {
    get length() {
      return m.size
    },
    key: (i) => [...m.keys()][i],
    getItem: (k) => m.get(k) ?? null,
    setItem: (k, v) => m.set(k, v),
    removeItem: (k) => m.delete(k),
    claves: () => [...m.keys()],
  }
}

function entorno(cabecera, { alPedir = () => {}, estado = 404, campos = [], roto = false } = {}) {
  const main = { dataset: { acceso: '/a/uno/acceso' } }
  const doc = { documentElement: { style: {} }, querySelector: () => main, querySelectorAll: () => campos }
  const hecho = []
  const location = { replace: (u) => hecho.push('ir ' + u), reload: () => hecho.push('recargar') }
  const local = almacen({
    'jighub:borrador:/a/uno/issues/1:t': 'x',
    'jighub:borrador:/a/dos/issues/1:t': 'y',
    'jighub:recientes:ana': JSON.stringify([{ b: '/a/uno' }, { b: '/a/dos' }]),
  })
  const comprueba = creaAcceso({
    doc,
    location,
    almacenes: () => {
      if (roto) throw new Error('sin almacenamiento')
      return [local]
    },
    setTimeout: () => 0,
    fetch: async () => {
      alPedir(main)
      return { status: estado, headers: { get: () => cabecera } }
    },
  })
  return { comprueba, hecho, local, doc }
}

test('un 404 sin la cabecera (proxy, versión vieja) no borra ni mueve nada', async () => {
  const e = entorno(null)
  await e.comprueba()
  assert.deepEqual(e.hecho, [])
  assert.equal(e.local.claves().length, 3)
})

test('«entrar» tapa y recarga sin borrar', async () => {
  const e = entorno('entrar')
  await e.comprueba()
  assert.deepEqual(e.hecho, ['recargar'])
  assert.equal(e.doc.documentElement.style.visibility, 'hidden')
  assert.equal(e.local.claves().length, 3)
})

test('«perdido» borra solo lo de ese proyecto y va a la página de sin acceso', async () => {
  const e = entorno('perdido')
  await e.comprueba()
  assert.deepEqual(e.hecho, ['ir /proyectos/sin-acceso'])
  assert.deepEqual(e.local.claves(), ['jighub:borrador:/a/dos/issues/1:t', 'jighub:recientes:ana'])
  assert.equal(e.local.getItem('jighub:recientes:ana'), JSON.stringify([{ b: '/a/dos' }]))
})

test('olvidar un proyecto se lleva también lo de «Varios archivos» y lo escrito en el diff, y deja lo de los demás', () => {
  const suyas = [
    'jighub:conserva:varios:/a/uno:ana',
    'jighub:borrador:diff:ana:n:/a/uno:3:x.go:n4',
    'jighub:borrador:diff:ana:n:/a/uno/propuestas/2:1:x.go:archivo',
    'jighub:borrador:diff:ana:r:/a/uno:7f0c',
  ]
  const ajenas = [
    'jighub:conserva:varios:/a/uno-bis:ana',
    'jighub:borrador:diff:ana:n:/a/uno-bis:3:x.go:n4',
    'jighub:borrador:diff:ana:r:/a/dos:7f0c',
  ]
  const local = almacen(Object.fromEntries([...suyas, ...ajenas].map((k) => [k, 'x'])))
  olvida('/a/uno', [local])
  assert.deepEqual(local.claves(), ajenas)
})

test('si entre tanto se pasó a otro proyecto, se borra el perdido y la página nueva no se toca', async () => {
  const e = entorno('perdido', { alPedir: (main) => (main.dataset.acceso = '/a/dos/acceso') })
  await e.comprueba()
  assert.deepEqual(e.hecho, [])
  assert.ok(e.local.claves().includes('jighub:borrador:/a/dos/issues/1:t'))
  assert.ok(!e.local.claves().includes('jighub:borrador:/a/uno/issues/1:t'))
})

test('un 503 con «perdido» no es una pérdida: no borra ni mueve nada', async () => {
  const e = entorno('perdido', { estado: 503 })
  await e.comprueba()
  assert.deepEqual(e.hecho, [])
  assert.equal(e.local.claves().length, 3)
})

test('«entrar» con texto sin enviar no recarga ni tapa', async () => {
  const e = entorno('entrar', { campos: [{ type: 'textarea', value: 'mi respuesta', defaultValue: '' }] })
  await e.comprueba()
  assert.deepEqual(e.hecho, [])
  assert.equal(e.doc.documentElement.style.visibility, undefined)
})

test('un buscador con texto no cuenta como algo sin enviar', async () => {
  const e = entorno('entrar', { campos: [{ type: 'search', value: 'abc', defaultValue: '' }] })
  await e.comprueba()
  assert.deepEqual(e.hecho, ['recargar'])
})

test('si no se puede borrar, la página perdida se quita igual', async () => {
  const e = entorno('perdido', { roto: true })
  await e.comprueba()
  assert.deepEqual(e.hecho, ['ir /proyectos/sin-acceso'])
  assert.equal(e.doc.documentElement.style.visibility, 'hidden')
})

test('una casilla marcada (la de los atajos de la cabecera) no cuenta como algo sin enviar', async () => {
  const e = entorno('entrar', { campos: [{ type: 'checkbox', value: 'on', defaultValue: '' }] })
  await e.comprueba()
  assert.deepEqual(e.hecho, ['recargar'])
})
